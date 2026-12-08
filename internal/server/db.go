package server

import (
	"database/sql"
	"net/url"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  pw_hash TEXT NOT NULL,
  is_admin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions(
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings(
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS user_prefs(
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  prefs TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS endpoints(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  base_url TEXT NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  shared INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  -- How this server takes a reasoning effort: reasoning_effort (flat) | reasoning (an object with "effort").
  effort_format TEXT NOT NULL DEFAULT 'reasoning_effort'
);
-- A soul is a reusable persona: a named system prompt a conversation can start from.
CREATE TABLE IF NOT EXISTS souls(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  prompt TEXT NOT NULL,
  shared INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
-- The prompt library: prompts worth keeping, and the answers different models gave to each.
CREATE TABLE IF NOT EXISTS prompts(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  content TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  shared INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS prompt_outputs(
  id INTEGER PRIMARY KEY,
  prompt_id INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
  model TEXT NOT NULL,
  endpoint TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL,
  reasoning TEXT NOT NULL DEFAULT '',
  meta TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_prompt_outputs_prompt ON prompt_outputs(prompt_id);
-- A tool the server can run for a model (currently: web search providers). The key never leaves the backend.
CREATE TABLE IF NOT EXISTS tools(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  provider TEXT NOT NULL,
  base_url TEXT NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  count INTEGER NOT NULL DEFAULT 5,
  shared INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS conversations(
  id INTEGER PRIMARY KEY,
  -- Public id (ULID). The integer id stays internal so foreign keys remain small.
  uid TEXT NOT NULL DEFAULT '',
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  system_prompt TEXT NOT NULL DEFAULT '',
  params TEXT NOT NULL DEFAULT '{}',
  shared INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  -- JSON array of the ids of the tools enabled for this conversation.
  tool_ids TEXT NOT NULL DEFAULT '[]',
  -- The schedule whose run created this conversation; NULL for one a person started.
  schedule_id INTEGER REFERENCES schedules(id) ON DELETE SET NULL
);
-- How one user has filed a conversation they can see. Personal: pinning or archiving a shared
-- conversation does not change it for anyone else.
CREATE TABLE IF NOT EXISTS conversation_marks(
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  pinned INTEGER NOT NULL DEFAULT 0,
  archived INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(user_id, conversation_id)
);
-- A target is one "column" of a conversation: an endpoint + model that answers every turn.
CREATE TABLE IF NOT EXISTS targets(
  id INTEGER PRIMARY KEY,
  conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  endpoint_id INTEGER REFERENCES endpoints(id) ON DELETE SET NULL,
  model TEXT NOT NULL,
  -- How hard this column's model should think; both are empty when left to the server's default.
  reasoning_effort TEXT NOT NULL DEFAULT '', -- sent as reasoning_effort, as is
  thinking TEXT NOT NULL DEFAULT ''          -- on | off: sent as chat_template_kwargs.enable_thinking
);
-- User messages have target_id NULL; each assistant message belongs to one target.
CREATE TABLE IF NOT EXISTS messages(
  id INTEGER PRIMARY KEY,
  conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  target_id INTEGER REFERENCES targets(id) ON DELETE CASCADE,
  turn INTEGER NOT NULL,
  role TEXT NOT NULL,
  content TEXT NOT NULL DEFAULT '',
  reasoning TEXT NOT NULL DEFAULT '',
  meta TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL,
  -- 1 = an older answer that was regenerated; kept for history and speed statistics.
  superseded INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_messages_conv ON messages(conversation_id, turn);
CREATE TABLE IF NOT EXISTS images(
  id TEXT PRIMARY KEY,
  owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
  mime TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS message_images(
  message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  image_id TEXT NOT NULL REFERENCES images(id),
  position INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_message_images_msg ON message_images(message_id);
CREATE INDEX IF NOT EXISTS idx_message_images_img ON message_images(image_id);
-- Admin-only audit log of requests sent to LLM servers (only written when LMG_REQUEST_LOG is on).
-- Deliberately not linked by foreign keys: entries outlive the conversations and users they refer to.
CREATE TABLE IF NOT EXISTS request_logs(
  id INTEGER PRIMARY KEY,
  created_at INTEGER NOT NULL,
  user_id INTEGER NOT NULL,
  username TEXT NOT NULL,
  conversation_id TEXT NOT NULL, -- the conversation's public id (ULID)
  endpoint TEXT NOT NULL,
  url TEXT NOT NULL,
  model TEXT NOT NULL,
  status INTEGER NOT NULL,
  duration_ms INTEGER NOT NULL,
  request_body TEXT NOT NULL,
  response_headers TEXT NOT NULL,
  response_body TEXT NOT NULL,
  truncated INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  aborted INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_request_logs_created ON request_logs(created_at);
-- A schedule sends a fixed prompt to chosen models at the times its cron expression gives.
-- Each run becomes a new conversation (conversations.schedule_id) owned by the schedule's owner.
CREATE TABLE IF NOT EXISTS schedules(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  cron TEXT NOT NULL,     -- standard 5-field expression, read in timezone
  timezone TEXT NOT NULL, -- IANA name, e.g. Asia/Taipei
  prompt TEXT NOT NULL,
  system_prompt TEXT NOT NULL DEFAULT '',
  targets TEXT NOT NULL DEFAULT '[]',  -- JSON array of {endpoint_id, model, reasoning_effort, thinking}
  tool_ids TEXT NOT NULL DEFAULT '[]', -- JSON array: the only tools a run may use
  enabled INTEGER NOT NULL DEFAULT 1,
  next_run_at INTEGER, -- NULL while disabled
  last_run_at INTEGER,
  last_error TEXT NOT NULL DEFAULT '', -- why the last run failed, or which of its models did; '' if it went well
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schedules_due ON schedules(enabled, next_run_at);
`

// OpenDB opens (creating if needed) the SQLite database and applies the schema.
func OpenDB(path string) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate upgrades databases created by earlier versions.
func migrate(db *sql.DB) error {
	var has bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('messages') WHERE name = 'superseded')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN superseded INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	// Earlier versions stored the request body in each answer's meta, readable by anyone who could
	// see the conversation. Request bodies now live only in the admin request log.
	if _, err := db.Exec(`UPDATE messages SET meta = json_remove(meta, '$.request') WHERE meta LIKE '%"request"%'`); err != nil {
		return err
	}
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('conversations') WHERE name = 'tool_ids')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE conversations ADD COLUMN tool_ids TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('endpoints') WHERE name = 'effort_format')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE endpoints ADD COLUMN effort_format TEXT NOT NULL DEFAULT 'reasoning_effort'`); err != nil {
			return err
		}
	}
	for _, col := range []string{"reasoning_effort", "thinking"} {
		if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('targets') WHERE name = ?)`, col).Scan(&has); err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE targets ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('conversations') WHERE name = 'schedule_id')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE conversations ADD COLUMN schedule_id INTEGER REFERENCES schedules(id) ON DELETE SET NULL`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_conversations_schedule ON conversations(schedule_id)`); err != nil {
		return err
	}
	return migrateConversationUIDs(db)
}

// migrateConversationUIDs gives conversations from before ULIDs a public id (keeping their
// creation time in it) and repoints the request log, which refers to conversations by public id.
func migrateConversationUIDs(db *sql.DB) error {
	var has bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('conversations') WHERE name = 'uid')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE conversations ADD COLUMN uid TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	rows, err := db.Query(`SELECT id, created_at FROM conversations WHERE uid = ''`)
	if err != nil {
		return err
	}
	type old struct{ id, createdAt int64 }
	var olds []old
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.id, &o.createdAt); err != nil {
			rows.Close()
			return err
		}
		olds = append(olds, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range olds {
		uid := newULID(o.createdAt)
		if _, err := db.Exec(`UPDATE conversations SET uid = ? WHERE id = ?`, uid, o.id); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE request_logs SET conversation_id = ? WHERE conversation_id = ?`, uid, o.id); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_uid ON conversations(uid)`)
	return err
}

func nowMs() int64 { return time.Now().UnixMilli() }
