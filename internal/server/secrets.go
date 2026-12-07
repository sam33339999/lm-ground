package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// API keys for endpoints and tools are stored encrypted (AES-256-GCM), never as plain text, so a
// copy of the database alone (a backup, a leaked file) does not reveal them. The server needs the
// keys in the clear to call the upstream services, so it holds the encryption key: either from
// LMG_SECRET_KEY, which keeps it out of the data directory entirely, or from a key file created
// next to the database on first run.

const sealedPrefix = "enc:v1:"

// ReadSecretKey returns the 32-byte key used to encrypt stored API keys and where it came from.
// A non-empty passphrase (LMG_SECRET_KEY) takes precedence over the key file. If there is neither,
// the error is fs.ErrNotExist.
func ReadSecretKey(dataDir, passphrase string) (key []byte, source string, err error) {
	if passphrase != "" {
		return PassphraseKey(passphrase), "LMG_SECRET_KEY", nil
	}
	path := filepath.Join(dataDir, "secret.key")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, path, err
	}
	key, err = hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, path, fmt.Errorf("%s is not a valid key file", path)
	}
	return key, path, nil
}

// PassphraseKey derives the encryption key from an LMG_SECRET_KEY value.
func PassphraseKey(passphrase string) []byte {
	sum := sha256.Sum256([]byte(passphrase))
	return sum[:]
}

// WriteSecretKeyFile stores a key as dataDir/secret.key, replacing any existing one atomically.
func WriteSecretKeyFile(dataDir string, key []byte) error {
	path := filepath.Join(dataDir, "secret.key")
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadSecretKey is ReadSecretKey for the server: with no passphrase and no key file yet, it
// creates the key file.
func LoadSecretKey(dataDir, passphrase string) ([]byte, error) {
	key, _, err := ReadSecretKey(dataDir, passphrase)
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	key = make([]byte, 32)
	rand.Read(key)
	return key, WriteSecretKeyFile(dataDir, key)
}

type sealer struct{ aead cipher.AEAD }

func newSealer(key []byte) (*sealer, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead}, nil
}

// seal encrypts a secret for storage. The empty string stays empty ("no key").
func (s *sealer) seal(plain string) string {
	if plain == "" {
		return ""
	}
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil))
}

// open decrypts a stored secret. It fails if the value was encrypted with a different key.
func (s *sealer) open(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	enc, ok := strings.CutPrefix(stored, sealedPrefix)
	if !ok {
		return stored, nil // written before encryption existed; migrateSecrets seals these at startup
	}
	raw, err := base64.RawStdEncoding.DecodeString(enc)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errors.New("stored key is corrupt")
	}
	plain, err := s.aead.Open(nil, raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("stored key cannot be decrypted with the current secret key")
	}
	return string(plain), nil
}

const undecryptable = "無法解密，請重新輸入"

// keyHint is what the UI shows for a stored key: its first and last characters with everything
// between replaced by asterisks. Short keys are fully masked, since their ends would give too much away.
func (s *sealer) keyHint(stored string) string {
	key, err := s.open(stored)
	if err != nil {
		return undecryptable
	}
	return maskKey(key)
}

func maskKey(key string) string {
	r := []rune(key)
	show := 4
	switch {
	case len(r) == 0:
		return ""
	case len(r) < 12:
		show = 0
	case len(r) < 20:
		show = 2
	}
	return string(r[:show]) + strings.Repeat("*", len(r)-2*show) + string(r[len(r)-show:])
}

// migrateSecrets encrypts API keys that an earlier version stored as plain text.
func (s *Server) migrateSecrets() error {
	migrated := 0
	for _, table := range []string{"endpoints", "tools"} {
		rows, err := s.db.Query(`SELECT id, api_key FROM ` + table + ` WHERE api_key <> '' AND api_key NOT LIKE '` + sealedPrefix + `%'`)
		if err != nil {
			return err
		}
		plain := map[int64]string{}
		for rows.Next() {
			var id int64
			var key string
			if err := rows.Scan(&id, &key); err != nil {
				rows.Close()
				return err
			}
			plain[id] = key
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for id, key := range plain {
			if _, err := s.db.Exec(`UPDATE `+table+` SET api_key = ? WHERE id = ?`, s.secrets.seal(key), id); err != nil {
				return err
			}
			migrated++
		}
	}
	if migrated > 0 {
		// Rewrite the file so the old plain-text values do not linger in freed pages.
		if _, err := s.db.Exec(`VACUUM`); err != nil {
			return err
		}
	}
	return nil
}
