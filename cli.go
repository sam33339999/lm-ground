package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// The generated env file is .env.example with a secret key filled in, so the two cannot drift.
//
//go:embed .env.example
var envTemplate string

const secretKeyLine = "# LMG_SECRET_KEY="

func usage(w io.Writer) {
	fmt.Fprint(w, `lm-ground: self-hosted playground for testing LLM servers

Usage:
  lm-ground [serve] [--addr ADDR]
      Start the server. Running lm-ground with no command does the same.
  lm-ground generate [--force]
      Write a commented env file with a fresh secret key.
  lm-ground user list
  lm-ground user reset-password NAME [--password-stdin]
      Set a new password (a random one is printed unless --password-stdin) and sign the user out.
  lm-ground user promote NAME | demote NAME
      Grant or remove the admin role.
  lm-ground backup [FILE] [--no-key]
      Write the database, images and secret.key to a .tar.gz. Safe while the server is running.
  lm-ground doctor [--offline]
      Check the configuration, the database, the stored API keys and the endpoints.
  lm-ground rekey --generate | --stdin | --file [--force]
      Re-encrypt the stored API keys with a new secret key. Stop the server first.
  lm-ground health
      Exit 0 if the server at LMG_ADDR answers /healthz (for container health checks).
  lm-ground version
  lm-ground help

Every command takes --env NAME|FILE and --data DIR.
--env takes an environment name (prod -> .env.prod) or a path to a file. Without it, .env is
read if there is one. Variables already set in the real environment win over the file.
`)
}

// envOptions are the --env and --data flags every command shares.
type envOptions struct {
	name, data *string
	file       string // the env file that was loaded, if any
}

func envFlags(fs *flag.FlagSet) *envOptions {
	return &envOptions{
		name: fs.String("env", "", "environment to use: a name (prod -> .env.prod) or a path to an env file; default .env"),
		data: fs.String("data", "", "data directory for the database and images (env LMG_DATA, default ./data)"),
	}
}

// load reads the env file into the environment and returns the data directory.
func (e *envOptions) load() string {
	e.file = envPath(*e.name)
	if err := loadDotEnv(e.file); err != nil {
		// The default .env is optional; an environment that was asked for by name has to exist.
		if *e.name != "" {
			log.Fatalf("env file: %v (create it with: lm-ground generate --env %s)", err, *e.name)
		}
		e.file = ""
	}
	if *e.data != "" {
		return *e.data
	}
	return envOr("LMG_DATA", "./data")
}

// parseArgs parses flags wherever they appear, so "user promote alice --env prod" works as well
// as "user promote --env prod alice". It returns the positional arguments.
func parseArgs(fs *flag.FlagSet, args []string) []string {
	var positional []string
	for {
		fs.Parse(args)
		if fs.NArg() == 0 {
			return positional
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// envPath turns the --env value into a file path: empty is .env, a bare name such as "prod" is
// .env.prod, and anything that looks like a path (or names an existing file) is used as is.
func envPath(name string) string {
	if name == "" {
		return ".env"
	}
	if strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return name
	}
	if st, err := os.Stat(name); err == nil && !st.IsDir() {
		return name
	}
	return ".env." + name
}

func generate(args []string) {
	fs := flag.NewFlagSet("lm-ground generate", flag.ExitOnError)
	envName := fs.String("env", "", "environment to write: a name (prod -> .env.prod) or a path; default .env")
	dataDir := fs.String("data", "", "data directory this environment will use (written as LMG_DATA)")
	force := fs.Bool("force", false, "overwrite the file if it already exists")
	if rest := parseArgs(fs, args); len(rest) > 0 {
		log.Fatalf("generate: unexpected argument %q", rest[0])
	}
	path := envPath(*envName)
	if !strings.Contains(envTemplate, secretKeyLine) {
		log.Fatal("generate: env template has no LMG_SECRET_KEY line")
	}

	out := envTemplate
	data := "./data"
	if *dataDir != "" {
		data = *dataDir
		out = strings.Replace(out, "#LMG_DATA=./data", "LMG_DATA="+data, 1)
	}
	// A data directory that is already in use encrypts its API keys with data/secret.key.
	// Switching it to LMG_SECRET_KEY would make those stored keys unreadable, so leave it alone.
	existing := false
	for _, name := range []string{"secret.key", "lm-ground.db"} {
		if _, err := os.Stat(filepath.Join(data, name)); err == nil {
			existing = true
		}
	}
	if !existing {
		raw := make([]byte, 32)
		rand.Read(raw)
		out = strings.Replace(out, secretKeyLine, "LMG_SECRET_KEY="+base64.StdEncoding.EncodeToString(raw), 1)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if *force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if errors.Is(err, os.ErrExist) {
		log.Fatalf("generate: %s already exists (use --force to overwrite)", path)
	} else if err != nil {
		log.Fatalf("generate: %v", err)
	}
	if _, err := f.WriteString(out); err != nil {
		log.Fatalf("generate: %v", err)
	}
	if err := f.Close(); err != nil {
		log.Fatalf("generate: %v", err)
	}

	fmt.Printf("wrote %s\n", path)
	if existing {
		fmt.Printf("%s already holds data, so LMG_SECRET_KEY was left unset: its API keys stay encrypted with %s\n", data, filepath.Join(data, "secret.key"))
	} else {
		fmt.Println("LMG_SECRET_KEY was set to a new random key; keep this file safe, stored API keys cannot be read without it")
	}
	if *envName == "" {
		fmt.Println("start with: lm-ground serve")
	} else {
		fmt.Printf("start with: lm-ground serve --env %s\n", *envName)
	}
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "lm-ground (unknown build)"
	}
	rev, when, dirty := "", "", ""
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			when = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+dirty"
			}
		}
	}
	if rev == "" {
		return "lm-ground (no version info) " + info.GoVersion
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	return fmt.Sprintf("lm-ground %s%s %s %s", rev, dirty, when, info.GoVersion)
}
