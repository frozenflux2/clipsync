package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	ModeClient = "client"
	ModeServer = "server"
)

// Config is what the app's Settings window edits. Whether ClipSync starts at
// login is not stored here: it is read from, and written to, the OS itself.
type Config struct {
	Mode   string `json:"mode"`   // ModeClient or ModeServer
	Server string `json:"server"` // client: host name or IP of the server
	Port   int    `json:"port"`   // client: server's port; server: port to listen on
	Secret string `json:"secret"`
	MaxMB  int    `json:"max_mb"`
	Notify bool   `json:"notify"` // show a notification when a clip arrives

	SyncFiles bool `json:"sync_files"` // also sync copied files and folders
	MaxFileMB int  `json:"max_file_mb"`
}

func defaultConfig() Config {
	return Config{Mode: ModeClient, Port: 7878, MaxMB: 50, SyncFiles: true, MaxFileMB: 1024}
}

func configDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "clipsync"), nil
}

func configPath() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// loadConfig returns the saved config, or defaults and found=false if there is
// none yet. A secret saved by `clipsync keygen` is carried over.
func loadConfig() (cfg Config, found bool, err error) {
	cfg = defaultConfig()
	path, err := configPath()
	if err != nil {
		return cfg, false, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if p, err := defaultSecretPath(); err == nil {
			if s, err := os.ReadFile(p); err == nil {
				cfg.Secret = strings.TrimSpace(string(s))
			}
		}
		return cfg, false, nil
	}
	if err != nil {
		return cfg, false, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return defaultConfig(), false, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, true, nil
}

func saveConfig(cfg Config) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Normalize cleans up what the user typed. A port typed into the server box
// ("1.2.3.4:9000") moves to the port field.
func (c Config) Normalize() Config {
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	c.Server = strings.TrimSpace(c.Server)
	c.Secret = strings.TrimSpace(c.Secret)
	if h, p, err := net.SplitHostPort(c.Server); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			c.Server, c.Port = h, n
		}
	}
	c.Server = strings.Trim(c.Server, "[]")
	if c.Port == 0 {
		c.Port = 7878
	}
	if c.MaxMB == 0 {
		c.MaxMB = 50
	}
	if c.MaxFileMB == 0 {
		c.MaxFileMB = 1024
	}
	return c
}

// Validate says what is missing or wrong, in words for the Settings window.
func (c Config) Validate() error {
	switch c.Mode {
	case ModeClient:
		if c.Server == "" {
			return errors.New("Enter the server's address (the IP or host name of the remote machine).")
		}
		if strings.ContainsAny(c.Server, " /") {
			return errors.New("The server address should be just an IP or host name, like 203.0.113.5.")
		}
	case ModeServer:
	default:
		return errors.New("Choose whether this computer is the client or the server.")
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("The port must be a number from 1 to 65535.")
	}
	if c.Secret == "" {
		return errors.New("Enter the secret, or press Generate to make one.")
	}
	if err := checkSecret(c.Secret); err != nil {
		return errors.New("The secret is too short: press Generate to make a strong one.")
	}
	if c.MaxMB < 1 || c.MaxMB > 1024 {
		return errors.New("The size limit must be from 1 to 1024 MB.")
	}
	if c.MaxFileMB < 0 || c.MaxFileMB > 1<<20 {
		return errors.New("The size limit for files must be from 1 MB to 1 TB.")
	}
	return nil
}

func (c Config) addr() string {
	host := c.Server
	if c.Mode == ModeServer {
		host = ""
	}
	return net.JoinHostPort(host, strconv.Itoa(c.Port))
}
