package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestLoginWinsOverConfigResolvers checks that a credential saved by :login is
// preferred over a token_file: a stale file would otherwise shadow the login
// the user just performed (and the engine would keep failing).
func TestLoginWinsOverConfigResolvers(t *testing.T) {
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth.json")
	t.Setenv("SEARCH_TUI_AUTH", auth)

	stale := filepath.Join(dir, "stale-token")
	if err := os.WriteFile(stale, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := LoadAuth()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Set("kagi", AuthEntry{Method: "session", Values: map[string]string{"token": "fresh-token"}}); err != nil {
		t.Fatal(err)
	}

	e := &Engine{key: "kagi", Name: "kagi", TokenFile: stale}
	got, err := e.Secret(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	if got != "fresh-token" {
		t.Errorf("token = %q, want the credential saved by :login", got)
	}

	// A literal in the config is still the most explicit choice.
	lit := &Engine{key: "kagi", Name: "kagi", Token: "literal", TokenFile: stale}
	got, err = lit.Secret(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	if got != "literal" {
		t.Errorf("token = %q, want the literal", got)
	}

	// With no login, the resolver still applies.
	if err := os.Remove(auth); err != nil {
		t.Fatal(err)
	}
	file := &Engine{key: "kagi", Name: "kagi", TokenFile: stale}
	got, err = file.Secret(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	if got != "stale" {
		t.Errorf("token = %q, want the file", got)
	}
}

// TestCredentialFileExpandsHome keeps "~/.config/kagi/session-token" usable as
// the path :login writes to.
func TestCredentialFileExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // what os.UserHomeDir reads on Windows
	e := &Engine{TokenFile: "~/.config/kagi/session-token"}
	want := filepath.Join(home, ".config/kagi/session-token")
	if got := e.CredentialFile("token"); got != want {
		t.Errorf("CredentialFile = %q, want %q", got, want)
	}
	if got := e.CredentialFile("api_key"); got != "" {
		t.Errorf("an unconfigured credential should have no file, got %q", got)
	}
	// A file the config does not name is not written.
	if err := WriteCredentialFile("", "x"); err != nil {
		t.Errorf("empty path: %v", err)
	}
}
