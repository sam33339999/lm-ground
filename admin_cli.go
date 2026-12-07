package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lm-ground/internal/server"
)

// openData opens the database of an existing data directory. Maintenance commands must not
// create an empty database just because --data or --env pointed at the wrong place.
func openData(dataDir string) *sql.DB {
	path := filepath.Join(dataDir, "lm-ground.db")
	if _, err := os.Stat(path); err != nil {
		log.Fatalf("no database at %s (check --data / --env)", path)
	}
	db, err := server.OpenDB(path)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	return db
}

func randomToken(bytes int) string {
	raw := make([]byte, bytes)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func readSecretLine(what string) string {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		if err != nil {
			log.Fatalf("no %s on standard input", what)
		}
		log.Fatalf("the %s on standard input is empty", what)
	}
	return line
}

// healthURL is where a server listening on addr can be reached from this machine.
func healthURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "", strings.TrimPrefix(addr, ":")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

func serverAnswers(addr string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(healthURL(addr))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func userCmd(args []string) {
	fs := flag.NewFlagSet("lm-ground user", flag.ExitOnError)
	env := envFlags(fs)
	fromStdin := fs.Bool("password-stdin", false, "reset-password: read the new password from standard input")
	rest := parseArgs(fs, args)
	if len(rest) == 0 {
		log.Fatal("user: expected list, reset-password NAME, promote NAME or demote NAME")
	}
	sub, rest := rest[0], rest[1:]
	name := ""
	switch {
	case sub == "list" && len(rest) == 0:
	case (sub == "reset-password" || sub == "promote" || sub == "demote") && len(rest) == 1:
		name = rest[0]
	default:
		log.Fatal("user: expected list, reset-password NAME, promote NAME or demote NAME")
	}
	db := openData(env.load())
	defer db.Close()

	var err error
	switch sub {
	case "list":
		users, err := server.ListUsers(db)
		if err != nil {
			log.Fatalf("user list: %v", err)
		}
		if len(users) == 0 {
			fmt.Println("no users yet; the first account to sign up becomes the admin")
		}
		for _, u := range users {
			role := "user"
			if u.IsAdmin {
				role = "admin"
			}
			fmt.Printf("%-4d %-24s %-6s %s\n", u.ID, u.Username, role, u.CreatedAt.Format("2006-01-02"))
		}
		return
	case "reset-password":
		password, generated := "", !*fromStdin
		if generated {
			password = randomToken(12)
		} else {
			password = readSecretLine("password")
		}
		if err = server.ResetPassword(db, name, password); err == nil {
			if generated {
				fmt.Printf("new password for %s: %s\n", name, password)
			} else {
				fmt.Printf("password for %s was changed\n", name)
			}
			fmt.Println("the user was signed out everywhere and should change it under 設定 > 帳號")
		}
	case "promote":
		if err = server.SetAdmin(db, name, true); err == nil {
			fmt.Printf("%s is now an admin\n", name)
		}
	case "demote":
		if err = server.SetAdmin(db, name, false); err == nil {
			fmt.Printf("%s is no longer an admin\n", name)
		}
	}
	if errors.Is(err, server.ErrNoUser) {
		log.Fatalf("user %s: no user named %q (see: lm-ground user list)", sub, name)
	} else if err != nil {
		log.Fatalf("user %s: %v", sub, err)
	}
}

func backup(args []string) {
	fs := flag.NewFlagSet("lm-ground backup", flag.ExitOnError)
	env := envFlags(fs)
	noKey := fs.Bool("no-key", false, "leave secret.key out of the archive")
	rest := parseArgs(fs, args)
	if len(rest) > 1 {
		log.Fatalf("backup: unexpected argument %q", rest[1])
	}
	dataDir := env.load()
	out := "lm-ground-backup-" + time.Now().Format("20060102-150405") + ".tar.gz"
	if len(rest) == 1 {
		out = rest[0]
	}
	db := openData(dataDir)
	defer db.Close()

	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		log.Fatalf("backup: %v", err)
	}
	err = server.Backup(context.Background(), db, dataDir, f, !*noKey)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out)
		log.Fatalf("backup: %v", err)
	}
	st, _ := os.Stat(out)
	fmt.Printf("wrote %s (%.1f MB)\n", out, float64(st.Size())/(1<<20))

	_, keyFileErr := os.Stat(filepath.Join(dataDir, "secret.key"))
	switch {
	case os.Getenv("LMG_SECRET_KEY") != "":
		fmt.Println("the stored API keys are encrypted with LMG_SECRET_KEY, which is not in the archive: keep it somewhere too")
	case *noKey:
		fmt.Println("secret.key was left out: without it the stored API keys in this backup cannot be read")
	case keyFileErr == nil:
		fmt.Println("the archive contains secret.key, which decrypts the stored API keys: treat it as a secret")
	}
	fmt.Printf("restore with: mkdir data && tar -xzf %s -C data\n", out)
}

func health(args []string) {
	fs := flag.NewFlagSet("lm-ground health", flag.ExitOnError)
	env := envFlags(fs)
	addr := fs.String("addr", "", "address the server listens on (env LMG_ADDR, default :8600)")
	if rest := parseArgs(fs, args); len(rest) > 0 {
		log.Fatalf("health: unexpected argument %q", rest[0])
	}
	env.load()
	if *addr == "" {
		*addr = envOr("LMG_ADDR", ":8600")
	}
	if err := serverAnswers(*addr); err != nil {
		fmt.Fprintf(os.Stderr, "unhealthy: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("ok")
}

func rekey(args []string) {
	fs := flag.NewFlagSet("lm-ground rekey", flag.ExitOnError)
	env := envFlags(fs)
	generate := fs.Bool("generate", false, "use a new random LMG_SECRET_KEY and print it")
	fromStdin := fs.Bool("stdin", false, "read the new LMG_SECRET_KEY from standard input")
	toFile := fs.Bool("file", false, "use a new random key file (data/secret.key) instead of LMG_SECRET_KEY")
	force := fs.Bool("force", false, "do not check whether the server is running")
	if rest := parseArgs(fs, args); len(rest) > 0 {
		log.Fatalf("rekey: unexpected argument %q", rest[0])
	}
	modes := 0
	for _, on := range []bool{*generate, *fromStdin, *toFile} {
		if on {
			modes++
		}
	}
	if modes != 1 {
		log.Fatal("rekey: choose exactly one of --generate, --stdin or --file")
	}
	dataDir := env.load()
	addr := envOr("LMG_ADDR", ":8600")
	if !*force && serverAnswers(addr) == nil {
		log.Fatalf("rekey: a server is answering on %s. Stop it first: it would keep encrypting with the old key (--force skips this check)", addr)
	}
	db := openData(dataDir)
	defer db.Close()

	oldKey, oldSource, err := server.ReadSecretKey(dataDir, os.Getenv("LMG_SECRET_KEY"))
	if errors.Is(err, errNotExist) {
		// No key has ever been created, so nothing can be encrypted yet.
		oldKey, oldSource = make([]byte, 32), ""
	} else if err != nil {
		log.Fatalf("rekey: %v", err)
	}

	var newKey []byte
	passphrase := ""
	switch {
	case *toFile:
		newKey = make([]byte, 32)
		rand.Read(newKey)
	case *generate:
		passphrase = randomToken(32)
		newKey = server.PassphraseKey(passphrase)
	default:
		passphrase = readSecretLine("new secret key")
		newKey = server.PassphraseKey(passphrase)
	}

	n, err := server.Rekey(db, oldKey, newKey)
	if err != nil {
		log.Fatalf("rekey: %v", err)
	}
	keyFile := filepath.Join(dataDir, "secret.key")
	if *toFile {
		if err := server.WriteSecretKeyFile(dataDir, newKey); err != nil {
			log.Fatalf("rekey: the API keys were re-encrypted but the key file could not be written: %v", err)
		}
	} else if err := os.Remove(keyFile); err != nil && !errors.Is(err, errNotExist) {
		log.Printf("rekey: could not remove the old %s: %v", keyFile, err)
	}

	fmt.Printf("re-encrypted %d stored API key(s)\n", n)
	switch {
	case *toFile:
		fmt.Printf("the new key is in %s\n", keyFile)
		if oldSource == "LMG_SECRET_KEY" {
			fmt.Println("IMPORTANT: remove LMG_SECRET_KEY from the environment / env file before starting the server; it would take precedence over the key file")
		}
	case *generate:
		fmt.Printf("LMG_SECRET_KEY=%s\n", passphrase)
		fmt.Println("IMPORTANT: put this line in the environment / env file before starting the server; the stored API keys cannot be read without it")
	default:
		fmt.Println("IMPORTANT: set LMG_SECRET_KEY to the new value in the environment / env file before starting the server")
	}
}

var errNotExist = iofs.ErrNotExist

func doctor(args []string) {
	fs := flag.NewFlagSet("lm-ground doctor", flag.ExitOnError)
	env := envFlags(fs)
	offline := fs.Bool("offline", false, "do not contact the configured endpoints")
	if rest := parseArgs(fs, args); len(rest) > 0 {
		log.Fatalf("doctor: unexpected argument %q", rest[0])
	}
	dataDir := env.load()

	failed := false
	ok := func(format string, a ...any) { fmt.Printf("ok    "+format+"\n", a...) }
	warn := func(format string, a ...any) { fmt.Printf("WARN  "+format+"\n", a...) }
	fail := func(format string, a ...any) { failed = true; fmt.Printf("FAIL  "+format+"\n", a...) }
	finish := func() {
		if failed {
			fmt.Println("\nproblems found")
			os.Exit(1)
		}
		fmt.Println("\nno problems found")
	}

	if env.file != "" {
		ok("env file: %s", env.file)
	} else {
		ok("env file: none (using the environment and defaults)")
	}
	addr := envOr("LMG_ADDR", ":8600")
	if err := serverAnswers(addr); err == nil {
		ok("server: running on %s", addr)
	} else {
		ok("server: not answering on %s", addr)
	}
	if envBool("LMG_REQUEST_LOG") {
		warn("request log: ENABLED, admins can read every user's conversations")
	}

	// Data directory.
	if st, err := os.Stat(dataDir); err != nil || !st.IsDir() {
		warn("data directory: %s does not exist yet; it is created on the first start", dataDir)
		finish()
		return
	}
	if probe, err := os.CreateTemp(dataDir, ".doctor-*"); err != nil {
		fail("data directory: %s is not writable: %v", dataDir, err)
	} else {
		probe.Close()
		os.Remove(probe.Name())
		ok("data directory: %s is writable", dataDir)
	}

	// Secret key. Read only: the server creates the key file, doctor must not.
	key, source, keyErr := server.ReadSecretKey(dataDir, os.Getenv("LMG_SECRET_KEY"))
	switch {
	case errors.Is(keyErr, errNotExist):
		warn("secret key: none yet; %s is created on the first start", source)
		key = make([]byte, 32)
	case keyErr != nil:
		fail("secret key: %v", keyErr)
	default:
		ok("secret key: from %s", source)
		if _, err := os.Stat(filepath.Join(dataDir, "secret.key")); err == nil && source == "LMG_SECRET_KEY" {
			warn("secret key: %s also exists but is ignored while LMG_SECRET_KEY is set", filepath.Join(dataDir, "secret.key"))
		}
	}

	// Database.
	dbPath := filepath.Join(dataDir, "lm-ground.db")
	if _, err := os.Stat(dbPath); err != nil {
		warn("database: %s does not exist yet; it is created on the first start", dbPath)
		finish()
		return
	}
	db, err := server.OpenDB(dbPath)
	if err != nil {
		fail("database: cannot open %s: %v", dbPath, err)
		finish()
		return
	}
	defer db.Close()
	if err := server.QuickCheck(db); err != nil {
		fail("database: integrity check failed: %v", err)
	} else {
		ok("database: %s passes the integrity check", dbPath)
	}

	if users, err := server.ListUsers(db); err != nil {
		fail("users: %v", err)
	} else {
		admins := 0
		for _, u := range users {
			if u.IsAdmin {
				admins++
			}
		}
		switch {
		case len(users) == 0:
			warn("users: none yet; the first account to sign up becomes the admin")
		case admins == 0:
			fail("users: %d but no admin (fix with: lm-ground user promote NAME)", len(users))
		default:
			ok("users: %d, %d admin", len(users), admins)
		}
	}

	if keyErr == nil || errors.Is(keyErr, errNotExist) {
		keys, err := server.StoredKeys(db, key)
		if err != nil {
			fail("stored API keys: %v", err)
		}
		good := 0
		for _, k := range keys {
			switch k.State {
			case "ok":
				good++
			case "plain":
				warn("stored API keys: %s %q is not encrypted yet; it will be on the next server start", k.Kind, k.Name)
			default:
				fail("stored API keys: %s %q cannot be decrypted with this secret key; it has to be entered again", k.Kind, k.Name)
			}
		}
		if err == nil {
			ok("stored API keys: %d of %d readable", good, len(keys))
		}

		if *offline {
			ok("endpoints: not checked (--offline)")
		} else {
			checks, err := server.CheckEndpoints(context.Background(), db, key, 5*time.Second)
			if err != nil {
				fail("endpoints: %v", err)
			}
			if err == nil && len(checks) == 0 {
				ok("endpoints: none configured")
			}
			for _, c := range checks {
				if c.Err != nil {
					warn("endpoint %q (%s): %v", c.Name, c.BaseURL, c.Err)
				} else {
					ok("endpoint %q (%s): %d models", c.Name, c.BaseURL, c.Models)
				}
			}
		}
	}
	finish()
}
