//go:build windows

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadWindowsConfigLocations(t *testing.T) {
	for _, tt := range []struct {
		name       string
		homeConfig string
		local      string
		wantTTL    time.Duration
		wantPort   int
		wantErr    bool
	}{
		{name: "home", homeConfig: "ttl: 5s\ndashboard_port: 9861\n", wantTTL: 5 * time.Second, wantPort: 9861},
		{name: "legacy fallback", local: "ttl: 10s\ndashboard_port: 9862\n", wantTTL: 10 * time.Second, wantPort: 9862},
		{name: "home takes precedence", homeConfig: "ttl: 5s\n", local: "ttl: 10s\ndashboard_port: 9862\n", wantTTL: 5 * time.Second, wantPort: 9847},
		{name: "invalid home does not fall back", homeConfig: "ttl: [invalid\n", local: "ttl: 10s\n", wantErr: true},
		{name: "defaults", wantTTL: 30 * time.Second, wantPort: 9847},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, local := t.TempDir(), t.TempDir()
			t.Setenv("USERPROFILE", home)
			t.Setenv("LOCALAPPDATA", local)
			t.Setenv("GHX_TTL", "")
			for path, content := range map[string]string{
				filepath.Join(home, ".ghx", "config.yaml"): tt.homeConfig,
				filepath.Join(local, "ghx", "config.yaml"): tt.local,
			} {
				if content == "" {
					continue
				}

				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}

			cfg, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, want error %v", err, tt.wantErr)
			}
			if !tt.wantErr && (cfg.TTL != tt.wantTTL || cfg.DashboardPort != tt.wantPort) {
				t.Fatalf("TTL = %v, DashboardPort = %d; want %v, %d", cfg.TTL, cfg.DashboardPort, tt.wantTTL, tt.wantPort)
			}
			if cfg.PIDFile != filepath.Join(local, "ghx", "ghxd.pid") {
				t.Errorf("PIDFile = %q", cfg.PIDFile)
			}
		})
	}
}

func TestLoadWindowsWithoutUserProfile(t *testing.T) {
	local := t.TempDir()
	t.Setenv("USERPROFILE", "")
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("GHX_TTL", "")
	path := filepath.Join(local, "ghx", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("ttl: 10s\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTL != 10*time.Second {
		t.Fatalf("TTL = %v, want 10s", cfg.TTL)
	}
}
