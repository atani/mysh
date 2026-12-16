package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/atani/mysh/internal/config"
)

func TestRunQueryRedashFromFileAndQueryOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// query_result with nil data -> "Query OK" path (no headers).
		_, _ = w.Write([]byte(`{"query_result":{"data":null}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	sqlPath := filepath.Join(dir, "q.sql")
	if err := os.WriteFile(sqlPath, []byte("SELECT 1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&config.Config{Connections: []config.Connection{redashConn("r", srv.URL)}}); err != nil {
		t.Fatal(err)
	}

	// Reading the SQL from a file exercises the sqlFile branch of runQueryRedash.
	if err := RunQuery([]string{"r", sqlPath}); err != nil {
		t.Fatalf("RunQuery redash from file: %v", err)
	}
}

func TestRunQueryRedashFileNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	setupConfig(t, redashConn("r", srv.URL))
	// Two positional args: name + a non-existent file -> "SQL file not found".
	if err := RunQuery([]string{"r", "/no/such/q.sql"}); err == nil {
		t.Error("expected SQL file not found error")
	}
}

func redashConn(name, url string) config.Connection {
	return config.Connection{
		Name:   name,
		Env:    "development",
		Redash: &config.RedashConfig{URL: url, APIKey: "plain-key", DataSourceID: 1},
	}
}

func TestRunQueryRedashSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Immediate query_result (no job polling).
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"query_result":{"data":{"columns":[{"name":"id","type":"integer"},{"name":"email","type":"string"}],"rows":[{"id":1,"email":"a@b.com"}]}}}`))
	}))
	defer srv.Close()

	setupConfig(t, redashConn("r", srv.URL))
	if err := RunQuery([]string{"r", "-e", "SELECT id, email FROM users"}); err != nil {
		t.Fatalf("RunQuery redash: %v", err)
	}
}

func TestRunQueryRedashWithMasking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"query_result":{"data":{"columns":[{"name":"email","type":"string"}],"rows":[{"email":"alice@example.com"}]}}}`))
	}))
	defer srv.Close()

	c := redashConn("r", srv.URL)
	c.Env = "production"
	c.Mask = &config.MaskConfig{Columns: []string{"email"}}
	setupConfig(t, c)

	if err := RunQuery([]string{"r", "-e", "SELECT email FROM users", "--mask"}); err != nil {
		t.Fatalf("RunQuery redash masking: %v", err)
	}
}

func TestRunQueryRedashError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))
	defer srv.Close()

	setupConfig(t, redashConn("r", srv.URL))
	if err := RunQuery([]string{"r", "-e", "SELECT 1"}); err == nil {
		t.Error("expected redash API error")
	}
}

func TestRunPingRedashSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	setupConfig(t, redashConn("r", srv.URL))
	if err := RunPing([]string{"r"}); err != nil {
		t.Fatalf("RunPing redash: %v", err)
	}
}

func TestRunPingRedashFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	setupConfig(t, redashConn("r", srv.URL))
	if err := RunPing([]string{"r"}); err == nil {
		t.Error("expected redash ping failure")
	}
}

// --mask on a connection without mask rules must still mask by value.
func TestRunQueryRedashForceMaskWithoutRules(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"query_result":{"data":{"columns":[{"name":"email","type":"string"}],"rows":[{"email":"alice@example.com"}]}}}`))
	}))
	defer srv.Close()
	setupConfig(t, redashConn("r", srv.URL))

	out := filepath.Join(t.TempDir(), "out.csv")
	if err := RunQuery([]string{"r", "--mask", "--format", "csv", "-o", out, "-e", "SELECT email FROM users"}); err != nil {
		t.Fatalf("RunQuery: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "email\na***@example.com\n"; string(got) != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestRunQueryNativeForceMaskWithoutRules(t *testing.T) {
	setupConfig(t, nativeConn("n"))
	_, db := withMockDB(t)
	db.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"x"}).AddRow("alice@example.com"))

	out := filepath.Join(t.TempDir(), "out.csv")
	if err := RunQuery([]string{"n", "--mask", "--format", "csv", "-o", out, "-e", "SELECT email AS x FROM users"}); err != nil {
		t.Fatalf("RunQuery: %v", err)
	}
	if got, _ := os.ReadFile(out); string(got) != "x\na***@example.com\n" {
		t.Errorf("output = %q", got)
	}
}

func TestRunQueryCLIMasksByNameAndValue(t *testing.T) {
	tests := []struct {
		name  string
		rules *config.MaskConfig
		want  string
	}{
		{"no rules", nil, "name,x\nAlice,a***@example.com\n"},
		{"rules not matching the alias", &config.MaskConfig{Columns: []string{"email"}}, "name,x\nAlice,a***@example.com\n"},
		{"rules matching a column", &config.MaskConfig{Columns: []string{"name"}}, "name,x\nA***,a***@example.com\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := dbConn("cli")
			c.Mask = tt.rules
			setupConfig(t, c)
			orig := execCommand
			execCommand = func(string, ...string) *exec.Cmd {
				return exec.Command("printf", "%s", "name\tx\nAlice\talice@example.com\n")
			}
			t.Cleanup(func() { execCommand = orig })

			out := filepath.Join(t.TempDir(), "out.csv")
			stderr := captureStderr(t, func() {
				if err := RunQuery([]string{"cli", "--mask", "--format", "csv", "-o", out, "-e", "SELECT 1"}); err != nil {
					t.Fatalf("RunQuery: %v", err)
				}
			})
			if !strings.Contains(stderr, "found in: x\n") {
				t.Errorf("stderr does not report the column masked by value: %q", stderr)
			}
			if got, _ := os.ReadFile(out); string(got) != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// A column without an alias is named after its expression.
func TestReportMaskingDoesNotLeakValues(t *testing.T) {
	stderr := captureStderr(t, func() {
		reportMasking([]string{"bob@example.com"}, []string{"alice@example.com"})
	})
	if strings.Contains(stderr, "bob@") || strings.Contains(stderr, "alice@") {
		t.Errorf("stderr leaks a value: %q", stderr)
	}
}

func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	orig := os.Stderr
	os.Stderr = file
	defer func() { os.Stderr = orig }()
	f()
	got, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}
