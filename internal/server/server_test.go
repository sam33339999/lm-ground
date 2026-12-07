package server

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestULID(t *testing.T) {
	// Reference encoding of the timestamp part from the ULID spec example.
	if got := newULID(1469918176385)[:10]; got != "01ARYZ6S41" {
		t.Fatalf("timestamp part = %q, want 01ARYZ6S41", got)
	}
	a, b := newULID(1000), newULID(2000)
	if !validULID(a) || !validULID(b) || a >= b {
		t.Fatalf("bad ulids %q %q", a, b)
	}
	if newULID(1000) == a {
		t.Fatal("random part repeated")
	}
	if validULID("01ARYZ6S41TSV4RRFFQ69G5FAU") || validULID("short") {
		t.Fatal("accepted an invalid ulid")
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"<think>hmm\nlet me see</think>\n\n「甘特圖範例」。":           "甘特圖範例",
		"reasoning cut off</think>Title: \"Gantt chart demo\"": "Gantt chart demo",
		"## **排序演算法比較**\n\n說明…":                                "排序演算法比較",
		"<think>only thinking</think>":                         "",
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecrets(t *testing.T) {
	a, _ := newSealer(make([]byte, 32))
	other := make([]byte, 32)
	other[0] = 1
	b, _ := newSealer(other)
	sealed := a.seal("sk-1234567890abcdefghijklmnop")
	if sealed == "" || sealed == a.seal("sk-1234567890abcdefghijklmnop") || !strings.HasPrefix(sealed, sealedPrefix) || strings.Contains(sealed, "1234567890") {
		t.Fatalf("bad sealed value %q", sealed)
	}
	if got, err := a.open(sealed); err != nil || got != "sk-1234567890abcdefghijklmnop" {
		t.Fatalf("open = %q, %v", got, err)
	}
	if _, err := b.open(sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
	if got, _ := a.open("legacy-plain"); got != "legacy-plain" {
		t.Fatal("legacy plaintext not passed through")
	}
	if a.seal("") != "" {
		t.Fatal("empty key must stay empty")
	}
	for in, want := range map[string]string{
		"":                              "",
		"short":                         "*****",
		"abcdefghijklmn":                "ab**********mn",
		"sk-1234567890abcdefghijklmnop": "sk-1*********************mnop",
	} {
		if got := maskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
	if a.keyHint(sealed) != "sk-1*********************mnop" || b.keyHint(sealed) != undecryptable {
		t.Fatal("bad key hint")
	}
}

func TestRekeyAndAdmin(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldKey, newKey := PassphraseKey("old"), PassphraseKey("new")
	seal, _ := newSealer(oldKey)
	for _, name := range []string{"a", "b"} {
		if _, err := db.Exec(`INSERT INTO users(username, pw_hash, is_admin, created_at) VALUES(?, 'x', ?, 0)`, name, name == "a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO endpoints(owner_id, name, base_url, api_key, created_at) VALUES(1, 'e', 'http://x', ?, 0)`, seal.seal("sk-secret")); err != nil {
		t.Fatal(err)
	}

	if _, err := Rekey(db, newKey, oldKey); err == nil {
		t.Fatal("rekey with the wrong old key succeeded")
	}
	if n, err := Rekey(db, oldKey, newKey); err != nil || n != 1 {
		t.Fatalf("rekey: n=%d err=%v", n, err)
	}
	var stored string
	db.QueryRow(`SELECT api_key FROM endpoints`).Scan(&stored)
	fresh, _ := newSealer(newKey)
	if got, err := fresh.open(stored); err != nil || got != "sk-secret" {
		t.Fatalf("after rekey: %q %v", got, err)
	}
	if keys, _ := StoredKeys(db, oldKey); len(keys) != 1 || keys[0].State != "broken" {
		t.Fatalf("old key should no longer open it: %+v", keys)
	}

	if err := SetAdmin(db, "a", false); err == nil {
		t.Fatal("demoted the only admin")
	}
	if err := SetAdmin(db, "b", true); err != nil {
		t.Fatal(err)
	}
	if err := SetAdmin(db, "a", false); err != nil {
		t.Fatal(err)
	}
	if err := ResetPassword(db, "nobody", "secret1"); err != ErrNoUser {
		t.Fatalf("want ErrNoUser, got %v", err)
	}
	if err := ResetPassword(db, "a", "secret1"); err != nil {
		t.Fatal(err)
	}
	var hash string
	db.QueryRow(`SELECT pw_hash FROM users WHERE username = 'a'`).Scan(&hash)
	if !checkPassword(hash, "secret1") {
		t.Fatal("new password does not verify")
	}
}
