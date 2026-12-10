package config

import (
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"
)

var validKey = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

// setServeEnv sets the minimum environment for a valid `serve` configuration.
func setServeEnv(t *testing.T) {
	t.Helper()
	t.Setenv("MARSHMAIL_DATABASE_URL", "postgres://u:p@localhost:5432/marshmail")
	t.Setenv("MARSHMAIL_PUBLIC_URL", "https://mail.example.com")
	t.Setenv("MARSHMAIL_SECRET_KEY", validKey)
	t.Setenv("MARSHMAIL_DEFAULT_IMAP_HOST", "imap.example.com")
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.LogFormat != "json" || c.LogLevel != "info" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if l, _ := c.SlogLevel(); l != slog.LevelInfo {
		t.Fatalf("level = %v", l)
	}
	if c.AuthMode != "imap" || c.DefaultIMAPPort != 993 || c.DefaultIMAPTLS != "implicit" ||
		c.DefaultSMTPPort != 587 || c.DefaultSMTPTLS != "starttls" || c.DefaultLoginFormat != "email" {
		t.Fatalf("unexpected server defaults: %+v", c)
	}
	if c.MaxAccountsPerUser != 5 || c.MirrorMaxMessageBytes != 50<<20 || c.MirrorQuotaPerAccount != 0 ||
		c.SyncPollInterval != 5*time.Minute || c.SyncMaxConnectionsPerAcct != 3 ||
		c.SyncInitialConcurrency != 2 || c.SyncBackfillRate != 5<<20 || c.UndoWindow != 10*time.Second ||
		c.BlobBackend != "fs" || c.BlobFSDir != "/data/blobs" || c.WorkerConcurrency != 4 || c.MaxAttachmentBytes != 25<<20 {
		t.Fatalf("unexpected limits defaults: %+v", c)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("MARSHMAIL_HTTP_ADDR", ":18080")
	t.Setenv("MARSHMAIL_LOG_FORMAT", "text")
	t.Setenv("MARSHMAIL_LOG_LEVEL", "debug")
	t.Setenv("MARSHMAIL_SYNC_POLL_INTERVAL", "30s")
	t.Setenv("MARSHMAIL_SYNC_BACKFILL_RATE", "512KB/s")
	t.Setenv("MARSHMAIL_MIRROR_QUOTA_PER_ACCOUNT", "2GB")
	t.Setenv("MARSHMAIL_CUSTOM_SERVER_ALLOWLIST", "a.example.com,b.example.com")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":18080" || c.LogFormat != "text" || c.LogLevel != "debug" ||
		c.SyncPollInterval != 30*time.Second || c.SyncBackfillRate != 512<<10 ||
		c.MirrorQuotaPerAccount != 2<<30 || len(c.CustomServerAllowlist) != 2 {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestSMTPHostDefaultsToIMAPHost(t *testing.T) {
	t.Setenv("MARSHMAIL_DEFAULT_IMAP_HOST", "imap.example.com")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultSMTPHost != "imap.example.com" {
		t.Fatalf("smtp host = %q", c.DefaultSMTPHost)
	}
	t.Setenv("MARSHMAIL_DEFAULT_SMTP_HOST", "smtp.example.com")
	if c, _ = Load(); c.DefaultSMTPHost != "smtp.example.com" {
		t.Fatalf("smtp host = %q", c.DefaultSMTPHost)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := map[string][2]string{
		"bad format":    {"MARSHMAIL_LOG_FORMAT", "xml"},
		"bad level":     {"MARSHMAIL_LOG_LEVEL", "loud"},
		"bad port":      {"MARSHMAIL_DEFAULT_IMAP_PORT", "abc"},
		"bad size":      {"MARSHMAIL_MIRROR_MAX_MESSAGE_BYTES", "lots"},
		"bad rate":      {"MARSHMAIL_SYNC_BACKFILL_RATE", "fast/s"},
		"bad duration":  {"MARSHMAIL_UNDO_WINDOW", "soon"},
		"bad bool":      {"MARSHMAIL_ALLOW_CUSTOM_SERVERS", "maybe"},
		"negative size": {"MARSHMAIL_MIRROR_QUOTA_PER_ACCOUNT", "-5MB"},
	}
	for name, kv := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv(kv[0], kv[1])
			if _, err := Load(); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestValidateServe(t *testing.T) {
	otherKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("o", 32)))
	tests := []struct {
		name    string
		env     map[string]string // overrides applied on top of the valid baseline
		wantErr string            // substring; empty = valid
	}{
		{name: "valid"},
		{name: "valid local mode without imap host", env: map[string]string{"MARSHMAIL_AUTH_MODE": "local", "MARSHMAIL_DEFAULT_IMAP_HOST": ""}},
		{name: "valid with previous key", env: map[string]string{"MARSHMAIL_SECRET_KEY_PREVIOUS": otherKey}},
		{name: "missing database url", env: map[string]string{"MARSHMAIL_DATABASE_URL": ""}, wantErr: "MARSHMAIL_DATABASE_URL"},
		{name: "missing public url", env: map[string]string{"MARSHMAIL_PUBLIC_URL": ""}, wantErr: "MARSHMAIL_PUBLIC_URL"},
		{name: "missing secret key", env: map[string]string{"MARSHMAIL_SECRET_KEY": ""}, wantErr: "MARSHMAIL_SECRET_KEY is required"},
		{name: "secret key not base64", env: map[string]string{"MARSHMAIL_SECRET_KEY": "%%%"}, wantErr: "base64"},
		{name: "secret key wrong length", env: map[string]string{"MARSHMAIL_SECRET_KEY": base64.StdEncoding.EncodeToString([]byte("short"))}, wantErr: "32 bytes"},
		{name: "previous key wrong length", env: map[string]string{"MARSHMAIL_SECRET_KEY_PREVIOUS": "AAAA"}, wantErr: "MARSHMAIL_SECRET_KEY_PREVIOUS"},
		{name: "bad auth mode", env: map[string]string{"MARSHMAIL_AUTH_MODE": "ldap"}, wantErr: "MARSHMAIL_AUTH_MODE"},
		{name: "imap mode needs host", env: map[string]string{"MARSHMAIL_DEFAULT_IMAP_HOST": ""}, wantErr: "MARSHMAIL_DEFAULT_IMAP_HOST"},
		{name: "bad imap tls", env: map[string]string{"MARSHMAIL_DEFAULT_IMAP_TLS": "ssl"}, wantErr: "MARSHMAIL_DEFAULT_IMAP_TLS"},
		{name: "tls none rejected", env: map[string]string{"MARSHMAIL_DEFAULT_IMAP_TLS": "none"}, wantErr: "MARSHMAIL_ALLOW_INSECURE_TRANSPORT"},
		{name: "smtp tls none rejected", env: map[string]string{"MARSHMAIL_DEFAULT_SMTP_TLS": "none"}, wantErr: "MARSHMAIL_ALLOW_INSECURE_TRANSPORT"},
		{name: "tls none allowed when insecure", env: map[string]string{"MARSHMAIL_DEFAULT_IMAP_TLS": "none", "MARSHMAIL_ALLOW_INSECURE_TRANSPORT": "true"}},
		{name: "port out of range", env: map[string]string{"MARSHMAIL_DEFAULT_SMTP_PORT": "70000"}, wantErr: "MARSHMAIL_DEFAULT_SMTP_PORT"},
		{name: "bad login format", env: map[string]string{"MARSHMAIL_DEFAULT_LOGIN_FORMAT": "uid"}, wantErr: "MARSHMAIL_DEFAULT_LOGIN_FORMAT"},
		{name: "localpart needs domain", env: map[string]string{"MARSHMAIL_DEFAULT_LOGIN_FORMAT": "localpart"}, wantErr: "MARSHMAIL_DEFAULT_DOMAIN"},
		{name: "localpart with domain", env: map[string]string{"MARSHMAIL_DEFAULT_LOGIN_FORMAT": "localpart", "MARSHMAIL_DEFAULT_DOMAIN": "example.com"}},
		{name: "max accounts zero", env: map[string]string{"MARSHMAIL_MAX_ACCOUNTS_PER_USER": "0"}, wantErr: "MARSHMAIL_MAX_ACCOUNTS_PER_USER"},
		{name: "connections below 2", env: map[string]string{"MARSHMAIL_SYNC_MAX_CONNECTIONS_PER_ACCOUNT": "1"}, wantErr: "MARSHMAIL_SYNC_MAX_CONNECTIONS_PER_ACCOUNT"},
		{name: "poll interval zero", env: map[string]string{"MARSHMAIL_SYNC_POLL_INTERVAL": "0s"}, wantErr: "MARSHMAIL_SYNC_POLL_INTERVAL"},
		{name: "initial concurrency zero", env: map[string]string{"MARSHMAIL_SYNC_INITIAL_CONCURRENCY": "0"}, wantErr: "MARSHMAIL_SYNC_INITIAL_CONCURRENCY"},
		{name: "backfill rate zero", env: map[string]string{"MARSHMAIL_SYNC_BACKFILL_RATE": "0"}, wantErr: "MARSHMAIL_SYNC_BACKFILL_RATE"},
		{name: "worker concurrency zero", env: map[string]string{"MARSHMAIL_WORKER_CONCURRENCY": "0"}, wantErr: "MARSHMAIL_WORKER_CONCURRENCY"},
		{name: "s3 needs endpoint and bucket", env: map[string]string{"MARSHMAIL_BLOB_BACKEND": "s3"}, wantErr: "MARSHMAIL_BLOB_S3_BUCKET is required"},
		{name: "s3 needs credentials", env: map[string]string{"MARSHMAIL_BLOB_BACKEND": "s3", "MARSHMAIL_BLOB_S3_ENDPOINT": "minio:9000", "MARSHMAIL_BLOB_S3_BUCKET": "marshmail"}, wantErr: "MARSHMAIL_BLOB_S3_SECRET_KEY"},
		{name: "s3 valid", env: map[string]string{"MARSHMAIL_BLOB_BACKEND": "s3", "MARSHMAIL_BLOB_S3_ENDPOINT": "minio:9000", "MARSHMAIL_BLOB_S3_BUCKET": "marshmail", "MARSHMAIL_BLOB_S3_ACCESS_KEY": "a", "MARSHMAIL_BLOB_S3_SECRET_KEY": "b"}},
		{name: "bad blob backend", env: map[string]string{"MARSHMAIL_BLOB_BACKEND": "gcs"}, wantErr: "MARSHMAIL_BLOB_BACKEND"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setServeEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			c, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			err = c.ValidateServe()
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("expected error containing %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestSecretKeys(t *testing.T) {
	setServeEnv(t)
	t.Setenv("MARSHMAIL_SECRET_KEY_PREVIOUS", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("p", 32))))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cur, prev, err := c.SecretKeys()
	if err != nil || len(cur) != 32 || string(prev) != strings.Repeat("p", 32) {
		t.Fatalf("cur=%d prev=%q err=%v", len(cur), prev, err)
	}
}

func TestParseSize(t *testing.T) {
	ok := map[string]int64{"0": 0, "123": 123, "1KB": 1024, "50MB": 50 << 20, "2 gb": 2 << 30, "7B": 7}
	for in, want := range ok {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "MB", "-1", "1.5MB", "abc", "99999999999TB"} {
		if _, err := parseSize(in); err == nil {
			t.Errorf("parseSize(%q) expected error", in)
		}
	}
}

func TestHardeningSettings(t *testing.T) {
	c := Config{TrustedProxies: []string{"10.0.0.1", " 172.16.0.0/12 ", "::ffff:192.168.1.1", ""}}
	got, err := c.TrustedProxyPrefixes()
	if err != nil || len(got) != 3 || got[0].String() != "10.0.0.1/32" || got[1].String() != "172.16.0.0/12" || got[2].String() != "192.168.1.1/32" {
		t.Fatalf("TrustedProxyPrefixes = %v, %v", got, err)
	}
	api, err1 := c.APIRateLimit()
	auth, err2 := c.AuthRateLimit()
	if err1 != nil || err2 != nil || api.Burst != 600 || auth.Burst != 20 || auth.Every != 3*time.Second {
		t.Fatalf("defaults: api=%+v auth=%+v %v %v", api, auth, err1, err2)
	}
	var errs []error
	Config{TrustedProxies: []string{"proxy.local"}, RateLimitAPI: "lots", RateLimitAuth: "5/x", AutoconfigISPDBURL: "ftp://x"}.validateHardening(&errs)
	if len(errs) != 4 {
		t.Fatalf("errors = %v", errs)
	}
}

func TestAutoconfigISPDBURL(t *testing.T) {
	for v, ok := range map[string]bool{"": true, "off": true, "https://ispdb.example/v1.1/": true, "http://10.0.0.2:8080/": true, "ispdb.example": false, "ftp://x/": false} {
		var errs []error
		Config{AutoconfigISPDBURL: v}.validateHardening(&errs)
		if (len(errs) == 0) != ok {
			t.Errorf("MARSHMAIL_AUTOCONFIG_ISPDB_URL=%q: errors %v", v, errs)
		}
	}
}

// TestLegacyEnv: a SILO_* variable of Silopost (the former name) whose
// MARSHMAIL_* counterpart is a setting and is not set stops Load with a
// message naming it and the migration guide.
func TestLegacyEnv(t *testing.T) {
	t.Setenv("SILO_DATABASE_URL", "postgres://old")
	t.Setenv("SILO_OAUTH_GOOGLE_CLIENT_ID", "old-client") // nested OAuthConfig
	t.Setenv("SILO_NOT_A_SETTING", "x")                   // no MARSHMAIL_ counterpart: ignored
	_, err := Load()
	if err == nil {
		t.Fatal("Load accepted SILO_ variables")
	}
	msg := err.Error()
	for _, want := range []string{"SILO_DATABASE_URL", "SILO_OAUTH_GOOGLE_CLIENT_ID", "MARSHMAIL_DATABASE_URL", MigrationGuideURL} {
		if !strings.Contains(msg, want) {
			t.Errorf("error lacks %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "SILO_NOT_A_SETTING") {
		t.Errorf("error names an unknown variable: %s", msg)
	}

	// Once the new names are set too, the old ones are ignored.
	t.Setenv("MARSHMAIL_DATABASE_URL", "postgres://new")
	t.Setenv("MARSHMAIL_OAUTH_GOOGLE_CLIENT_ID", "new-client")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://new" {
		t.Errorf("database url = %q", c.DatabaseURL)
	}
}
