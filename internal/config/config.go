package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultBaseURL          = "https://dialhard.com"
	DefaultRatesURL         = "https://embed.dialhard.com"
	maxCredentialsFileBytes = 64 * 1024
)

// AuthKind indicates how stored credentials were obtained.
type AuthKind string

const (
	AuthKindNone  AuthKind = ""
	AuthKindPAT   AuthKind = "pat"
	AuthKindOAuth AuthKind = "oauth"
)

// Credentials holds the persisted authentication state in ~/.config/dialhard/credentials.json.
type Credentials struct {
	AuthKind           AuthKind  `json:"auth_kind"`
	BaseURL            string    `json:"base_url,omitempty"`
	AccessToken        string    `json:"access_token,omitempty"`
	RefreshToken       string    `json:"refresh_token,omitempty"`
	TokenType          string    `json:"token_type,omitempty"`
	Scope              string    `json:"scope,omitempty"`
	ExpiresAt          time.Time `json:"expires_at,omitempty"`
	ClientID           string    `json:"client_id,omitempty"`
	TokenEndpoint      string    `json:"token_endpoint,omitempty"`
	RevocationEndpoint string    `json:"revocation_endpoint,omitempty"`
	UpdatedAt          time.Time `json:"updated_at,omitempty"`
}

// IsExpired reports whether an OAuth access token is expired or within 30s of expiry.
func (c *Credentials) IsExpired(now time.Time) bool {
	if c == nil || c.AuthKind != AuthKindOAuth || c.ExpiresAt.IsZero() {
		return false
	}
	return !now.Add(30 * time.Second).Before(c.ExpiresAt)
}

// Store manages reading and writing credentials on disk with strict permissions (0700/0600).
type Store struct {
	Path string
}

// DefaultStore returns the XDG-compliant credential store path.
func DefaultStore() (*Store, error) {
	if override := strings.TrimSpace(os.Getenv("DIALHARD_CONFIG_DIR")); override != "" {
		return &Store{Path: filepath.Join(override, "credentials.json")}, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config dir: %w", err)
	}
	return &Store{Path: filepath.Join(dir, "dialhard", "credentials.json")}, nil
}

// Load reads credentials from disk without following symlinks, verifying regular file type,
// owner-only permissions, and bounded file size. Missing files return an empty Credentials struct.
func (s *Store) Load() (*Credentials, error) {
	f, err := openCredentialFileNoFollow(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Credentials{}, nil
		}
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxCredentialsFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	if len(data) > maxCredentialsFileBytes {
		return nil, fmt.Errorf("credentials file %s exceeds maximum size of %d bytes", s.Path, maxCredentialsFileBytes)
	}

	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("parse credentials file %s: %w", s.Path, err)
	}
	return &creds, nil
}

// Save writes credentials atomically with 0700 directory and 0600 file permissions.
func (s *Store) Save(creds *Credentials) error {
	if creds == nil {
		return errors.New("credentials cannot be nil")
	}
	dir := filepath.Dir(s.Path)
	if err := rejectSymlinkDir(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	copyCreds := *creds
	copyCreds.UpdatedAt = time.Now().UTC()

	data, err := json.MarshalIndent(&copyCreds, "", "  ")
	if err != nil {
		return fmt.Errorf("encode credentials: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp credentials file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp credentials file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp credentials file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp credentials file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp credentials file: %w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("replace credentials file: %w", err)
	}
	cleanup = false
	return nil
}

// Clear removes the stored credentials file.
func (s *Store) Clear() error {
	if err := rejectSymlinkDir(filepath.Dir(s.Path)); err != nil {
		return err
	}
	err := os.Remove(s.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove credentials: %w", err)
	}
	return nil
}

// ResolveBaseURL picks the API base URL from flag > env > stored creds > default.
func ResolveBaseURL(flagVal string, creds *Credentials) string {
	for _, candidate := range []string{
		flagVal,
		os.Getenv("DIALHARD_BASE_URL"),
		credsBaseURL(creds),
		DefaultBaseURL,
	} {
		trimmed := strings.TrimRight(strings.TrimSpace(candidate), "/")
		if trimmed != "" {
			return trimmed
		}
	}
	return DefaultBaseURL
}

// ResolveRatesURL picks the public rates catalog base URL from flag > env > default.
func ResolveRatesURL(flagVal string) string {
	for _, candidate := range []string{
		flagVal,
		os.Getenv("DIALHARD_RATES_URL"),
		DefaultRatesURL,
	} {
		trimmed := strings.TrimRight(strings.TrimSpace(candidate), "/")
		if trimmed != "" {
			return trimmed
		}
	}
	return DefaultRatesURL
}

func credsBaseURL(creds *Credentials) string {
	if creds == nil {
		return ""
	}
	return creds.BaseURL
}

// TokenHint returns a non-secret display summary (prefix + last 4 chars) safe for logs and status output.
func TokenHint(token string) string {
	t := strings.TrimSpace(token)
	if t == "" {
		return ""
	}
	if len(t) <= 8 {
		return "****"
	}
	if strings.HasPrefix(t, "dh_mcp_") {
		return "dh_mcp_...****" + t[len(t)-4:]
	}
	return t[:4] + "...****" + t[len(t)-4:]
}
