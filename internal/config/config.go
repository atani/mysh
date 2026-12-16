package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/atani/mysh/internal/mask"
	"gopkg.in/yaml.v3"
)

// maskWarningsWriter is where mask-config warnings are written. Overridable for tests.
var maskWarningsWriter io.Writer = os.Stderr

type SSHConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port,omitempty"`
	User string `yaml:"user"`
	Key  string `yaml:"key,omitempty"`
}

// DriverCLI uses the mysql/mycli command-line client.
const DriverCLI = "cli"

// DriverNative uses Go's database/sql (go-sql-driver/mysql for MySQL, pgx for
// PostgreSQL). For MySQL it supports 4.x old_password authentication.
const DriverNative = "native"

// DBTypeMySQL is the MySQL database type. It is also the meaning of an empty
// type, so configs written before PostgreSQL support keep working unchanged.
const DBTypeMySQL = "mysql"

// DBTypePostgres is the PostgreSQL database type (including Supabase).
const DBTypePostgres = "postgres"

// Default server ports per database type.
const (
	DefaultMySQLPort    = 3306
	DefaultPostgresPort = 5432
)

// SSLModes lists the PostgreSQL sslmode values mysh accepts, in libpq order.
var SSLModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

// DefaultSSLMode is the sslmode used for PostgreSQL connections that do not
// set one, matching libpq's default.
const DefaultSSLMode = "prefer"

type DBConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port,omitempty"`
	User     string `yaml:"user"`
	Database string `yaml:"database"`
	Password string `yaml:"password"` // encrypted
	Driver   string `yaml:"driver,omitempty"`
	Type     string `yaml:"type,omitempty"`    // "" or "mysql" = MySQL, "postgres" = PostgreSQL
	SSLMode  string `yaml:"sslmode,omitempty"` // PostgreSQL only
}

// IsPostgres reports whether this is a PostgreSQL connection.
func (d *DBConfig) IsPostgres() bool {
	return d.Type == DBTypePostgres
}

// Validate reports configuration errors that would otherwise make the
// connection silently fall back to the wrong database type or driver.
func (d *DBConfig) Validate() error {
	switch d.Type {
	case "", DBTypeMySQL:
		if d.SSLMode != "" {
			return fmt.Errorf("sslmode is only supported for PostgreSQL connections (type: postgres)")
		}
	case DBTypePostgres:
		if d.Driver == DriverCLI {
			return fmt.Errorf("driver %q is not supported for PostgreSQL connections; PostgreSQL always uses the native driver", DriverCLI)
		}
		if d.SSLMode != "" && !ValidSSLMode(d.SSLMode) {
			return fmt.Errorf("invalid sslmode %q: must be one of %s", d.SSLMode, strings.Join(SSLModes, ", "))
		}
		// The driver reads a comma-separated host as a fallback list and a
		// path as a Unix socket, which is never encrypted.
		if strings.Contains(d.Host, ",") {
			return fmt.Errorf("invalid host %q: multiple hosts are not supported", d.Host)
		}
		if strings.ContainsAny(d.Host, `/\`) {
			return fmt.Errorf("invalid host %q: Unix socket paths are not supported; use a host name or IP address", d.Host)
		}
	default:
		return fmt.Errorf("unknown database type %q: must be %q or %q", d.Type, DBTypeMySQL, DBTypePostgres)
	}
	return nil
}

// ValidSSLMode reports whether mode is a recognized PostgreSQL sslmode.
func ValidSSLMode(mode string) bool {
	for _, m := range SSLModes {
		if m == mode {
			return true
		}
	}
	return false
}

// EffectiveDriver returns the driver to use. PostgreSQL always uses the native
// driver; MySQL defaults to "cli".
func (d *DBConfig) EffectiveDriver() string {
	if d.IsPostgres() || d.Driver == DriverNative {
		return DriverNative
	}
	return DriverCLI
}

// EffectivePort returns the configured port, or the default port for the
// database type when none is set.
func (d *DBConfig) EffectivePort() int {
	if d.Port != 0 {
		return d.Port
	}
	return DefaultPort(d.Type)
}

// EffectiveSSLMode returns the PostgreSQL sslmode, defaulting to "prefer".
func (d *DBConfig) EffectiveSSLMode() string {
	if d.SSLMode != "" {
		return d.SSLMode
	}
	return DefaultSSLMode
}

// DefaultPort returns the default server port for a database type.
func DefaultPort(dbType string) int {
	if dbType == DBTypePostgres {
		return DefaultPostgresPort
	}
	return DefaultMySQLPort
}

// TypeLabel returns the human-readable product name for a database type.
func TypeLabel(dbType string) string {
	if dbType == DBTypePostgres {
		return "PostgreSQL"
	}
	return "MySQL"
}

type MaskConfig struct {
	Columns  []string `yaml:"columns,omitempty"`
	Patterns []string `yaml:"patterns,omitempty"`
}

// Environments defines the recognized environment values in display order.
var Environments = []string{"production", "staging", "development"}

// EnvironmentLabels maps environment values to display labels.
var EnvironmentLabels = map[string]string{
	"production":  "Production",
	"staging":     "Staging",
	"development": "Development",
	"":            "Other",
}

type RedashConfig struct {
	URL          string `yaml:"url"`
	APIKey       string `yaml:"api_key"`       // encrypted
	DataSourceID int    `yaml:"data_source_id"` // Redash data source ID
}

type Connection struct {
	Name   string        `yaml:"name"`
	Env    string        `yaml:"env,omitempty"` // production, staging, development
	SSH    *SSHConfig    `yaml:"ssh,omitempty"`
	DB     DBConfig      `yaml:"db"`
	Redash *RedashConfig `yaml:"redash,omitempty"`
	Mask   *MaskConfig   `yaml:"mask,omitempty"`
}

// IsRedash returns true if this connection uses the Redash API.
func (c *Connection) IsRedash() bool {
	return c.Redash != nil && c.Redash.URL != ""
}

// HasMaskConfig returns true if the connection has any mask rules configured.
func (c *Connection) HasMaskConfig() bool {
	return c.Mask != nil && (len(c.Mask.Columns) > 0 || len(c.Mask.Patterns) > 0)
}

// MaskRules returns the configured mask columns and patterns. Both are nil when
// the connection has no mask config, which happens with `run --mask`.
func (c *Connection) MaskRules() (columns, patterns []string) {
	if c.Mask == nil {
		return nil, nil
	}
	return c.Mask.Columns, c.Mask.Patterns
}

// ShouldMask returns true if masking should be applied given TTY status.
// Production environments always mask by default (use --raw to override).
// Staging environments mask only when output is piped (non-TTY).
// Development environments never mask.
func (c *Connection) ShouldMask(isTTY bool) bool {
	if !c.HasMaskConfig() {
		return false
	}
	if c.Env == "development" {
		return false
	}
	if c.Env == "production" {
		return true
	}
	return !isTTY
}

// ConfigVersion is the current schema version.
const ConfigVersion = 1

type Config struct {
	Version     int          `yaml:"version,omitempty"`
	Connections []Connection `yaml:"connections"`
}

func Dir() string {
	// On Windows, use the standard config directory (%AppData%).
	// On Unix, use ~/.config for backward compatibility with existing installs.
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "mysh")
	}
	if dir, err := os.UserConfigDir(); err == nil && os.PathSeparator == '\\' {
		// Windows: os.UserConfigDir() returns %AppData%
		return filepath.Join(dir, "mysh")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mysh")
}

func Path() string {
	return filepath.Join(Dir(), "connections.yaml")
}

func QueriesDir() string {
	return filepath.Join(Dir(), "queries")
}

func TunnelsDir() string {
	return filepath.Join(Dir(), "tunnels")
}

func EnsureDir() error {
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}
	if err := os.MkdirAll(QueriesDir(), 0700); err != nil {
		return fmt.Errorf("creating queries directory: %w", err)
	}
	if err := os.MkdirAll(TunnelsDir(), 0700); err != nil {
		return fmt.Errorf("creating tunnels directory: %w", err)
	}
	return nil
}

func Load() (*Config, error) {
	path := Path()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{}, nil
		}
		return nil, fmt.Errorf("reading config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	for _, w := range MaskConfigWarnings(&cfg) {
		fmt.Fprintln(maskWarningsWriter, w)
	}
	return &cfg, nil
}

// MaskConfigWarnings returns human-readable warnings for mask rules that look
// malformed (e.g. contain internal whitespace). Leading/trailing whitespace is
// tolerated at match time but is still reported here so users can clean it up.
func MaskConfigWarnings(cfg *Config) []string {
	if cfg == nil {
		return nil
	}
	var warnings []string
	for _, conn := range cfg.Connections {
		if conn.Mask == nil {
			continue
		}
		for _, col := range conn.Mask.Columns {
			if msg := maskEntryWarning(conn.Name, "columns", col); msg != "" {
				warnings = append(warnings, msg)
			}
		}
		for _, pat := range conn.Mask.Patterns {
			if msg := maskEntryWarning(conn.Name, "patterns", pat); msg != "" {
				warnings = append(warnings, msg)
			}
		}
	}
	return warnings
}

func maskEntryWarning(connName, field, value string) string {
	trimmed := strings.TrimFunc(value, mask.IsInvisibleRune)
	if trimmed == "" {
		if value != "" {
			return fmt.Sprintf("[mysh] warning: connection %q mask.%s contains a whitespace-only entry; ignored", connName, field)
		}
		return fmt.Sprintf("[mysh] warning: connection %q mask.%s contains an empty entry; ignored", connName, field)
	}
	if strings.IndexFunc(trimmed, mask.IsInvisibleRune) >= 0 {
		return fmt.Sprintf("[mysh] warning: connection %q mask.%s entry %q contains whitespace; mask will likely not apply. Remove the space or fix the typo.", connName, field, value)
	}
	return ""
}

func Save(cfg *Config) error {
	if err := EnsureDir(); err != nil {
		return err
	}

	cfg.Version = ConfigVersion

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}

	return os.WriteFile(Path(), data, 0600)
}

func (c *Config) Find(name string) *Connection {
	for i := range c.Connections {
		if c.Connections[i].Name == name {
			return &c.Connections[i]
		}
	}
	return nil
}

func (c *Config) Add(conn Connection) error {
	if c.Find(conn.Name) != nil {
		return fmt.Errorf("connection %q already exists", conn.Name)
	}
	c.Connections = append(c.Connections, conn)
	return nil
}

func (c *Config) Remove(name string) error {
	for i := range c.Connections {
		if c.Connections[i].Name == name {
			c.Connections = append(c.Connections[:i], c.Connections[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("connection %q not found", name)
}
