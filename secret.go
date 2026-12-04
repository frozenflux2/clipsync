package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// minSecretLen keeps out guessable secrets. A secret from keygen is 43
// characters (32 random bytes).
const minSecretLen = 32

func defaultSecretPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "clipsync", "secret"), nil
}

func generateSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func checkSecret(s string) error {
	if len(s) < minSecretLen {
		return fmt.Errorf("the secret is too short (%d characters, need at least %d): make one with `clipsync keygen`", len(s), minSecretLen)
	}
	return nil
}

func saveSecret(path, secret string, force bool) error {
	if err := checkSecret(secret); err != nil {
		return err
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s already exists; pass -force to replace it", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(secret+"\n"), 0o600)
}

// loadSecret reads the secret from, in order: the -secret-file flag, the
// CLIPSYNC_SECRET environment variable, or the default file.
func loadSecret(flagPath string) ([]byte, error) {
	var s, where string
	switch env := os.Getenv("CLIPSYNC_SECRET"); {
	case flagPath == "" && env != "":
		s, where = env, "CLIPSYNC_SECRET"
	default:
		path := flagPath
		if path == "" {
			var err error
			if path, err = defaultSecretPath(); err != nil {
				return nil, err
			}
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) && flagPath == "" {
			// Set up through the app instead: use its secret.
			if cfg, found, _ := loadConfig(); found && cfg.Secret != "" {
				b, err = []byte(cfg.Secret), nil
				path = "the app's settings"
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("no secret at %s: run `clipsync keygen` on one machine and `clipsync set-secret` on the other", path)
		}
		if err != nil {
			return nil, err
		}
		s, where = string(b), path
	}
	s = strings.TrimSpace(s)
	if err := checkSecret(s); err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	return []byte(s), nil
}
