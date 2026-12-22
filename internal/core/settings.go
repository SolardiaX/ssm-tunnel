package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
)

// Changing settings from the app (4.1, "Editing from the app"). The settings window reads every editable value with
// ConfigView and sends changes with UpdateConfig; the core validates them with the same rules as loading, writes
// config.yaml in place (comments kept) and applies the result like a hot reload (4.8).

// ConfigView is what the settings window shows (config.get).
type ConfigView struct {
	// Revision identifies the file content the view was built from; UpdateConfig refuses changes made against
	// another revision (the file was changed elsewhere in between).
	Revision string `json:"revision"`
	Path     string `json:"path"`
	// Error is set when the config has errors: the app doesn't edit it until it is fixed by hand.
	Error *msg.M `json:"error,omitempty"`
	*config.SettingsView
}

// ConflictError means the config file changed since the view the changes were made against.
type ConflictError struct{}

func (ConflictError) Error() string { return msg.New("config.changed_outside").String() }

// Message implements msg.Messager.
func (ConflictError) Message() msg.M { return msg.New("config.changed_outside") }

// InvalidChangeError means the changed config would not be valid; nothing was written.
type InvalidChangeError struct{ Err error }

func (e *InvalidChangeError) Error() string { return e.Message().String() }
func (e *InvalidChangeError) Unwrap() error { return e.Err }

// Message implements msg.Messager.
func (e *InvalidChangeError) Message() msg.M {
	if errors.Is(e.Err, config.ErrUnsupportedLayout) {
		return msg.New("config.edit_unsupported")
	}
	return msg.New("config.edit_invalid").WithErr(e.Err)
}

// UpdateEffects tells the UI what saving does, so it can say so first (from a dry run) or afterwards.
type UpdateEffects struct {
	Revision string `json:"revision,omitempty"` // of the written file (not set for a dry run)
	// Disconnect lists connected tunnels whose connection settings change: they are disconnected and not
	// reconnected on their own (4.8).
	Disconnect []string `json:"disconnect,omitempty"`
	// Renamed lists tunnels whose name, and so SSH alias, changes.
	Renamed []Rename `json:"renamed,omitempty"`
}

// Rename is one renamed tunnel.
type Rename struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func revision(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func readConfig(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return data, nil
}

// ConfigView reads the config file and returns its editable settings.
func (m *Manager) ConfigView() (*ConfigView, error) {
	data, err := readConfig(m.cfgPath)
	if err != nil {
		return nil, err
	}
	v := &ConfigView{Revision: revision(data), Path: m.cfgPath}
	cfg, err := config.Parse(data, m.configOptions())
	if err != nil {
		v.Error = msg.New("config.fix_first").WithErr(err).Ptr()
		return v, nil
	}
	if v.SettingsView, err = config.Settings(data, cfg); err != nil {
		return nil, err
	}
	return v, nil
}

// UpdateConfig applies changes made against revision. With dryRun it only validates and reports the effects.
// It runs under the shared state lock (4.9), like the other writers.
func (m *Manager) UpdateConfig(rev string, changes []config.SettingChange, dryRun bool) (*UpdateEffects, error) {
	var out []byte
	var newCfg *config.Config
	var diff config.Diff
	err := WithStateLock(m.env.StateDir, func() error {
		data, err := readConfig(m.cfgPath)
		if err != nil {
			return err
		}
		if revision(data) != rev {
			return ConflictError{}
		}
		old, err := config.Parse(data, m.configOptions())
		if err != nil {
			return &UsageError{msg.Errorf("config.fix_first", "error", err.Error())}
		}
		if out, err = config.Edit(data, changes); err != nil {
			return &InvalidChangeError{err}
		}
		if newCfg, err = config.Parse(out, m.configOptions()); err != nil {
			return &InvalidChangeError{err}
		}
		diff = config.Compare(old, newCfg)
		if dryRun {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(m.cfgPath), 0o700); err != nil {
			return err
		}
		return atomicfile.WritePreserving(m.cfgPath, out, 0o600)
	})
	if err != nil {
		return nil, err
	}
	eff := &UpdateEffects{}
	m.mu.Lock()
	for _, c := range diff.Changed {
		if c.Reconnect && m.runs[c.New.ID().String()] != nil {
			eff.Disconnect = append(eff.Disconnect, c.Old.Name)
		}
		if c.Renamed {
			eff.Renamed = append(eff.Renamed, Rename{Old: c.Old.Name, New: c.New.Name})
		}
	}
	m.mu.Unlock()
	if dryRun {
		return eff, nil
	}
	eff.Revision = revision(out)
	// Our own write: hot reload doesn't report it again (4.8); the effects are applied here, quietly, since the
	// settings window showed them before saving.
	m.watcher.NoteWritten(out, newCfg)
	m.applyConfig(newCfg, diff, true)
	m.hooks.emit(Event{Text: fmt.Sprintf("Settings saved: %d change(s), %s", len(changes), diff.Summary())})
	return eff, nil
}
