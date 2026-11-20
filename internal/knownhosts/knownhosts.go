package knownhosts

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"ssm-tunnel/internal/atomicfile"
)

// BackupSuffix is the suffix of the pre-cleanup backup file; only the latest one is kept.
const BackupSuffix = ".ssm-tunnel-bak"

var reInstanceID = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// Entry is a known_hosts record that will be removed.
type Entry struct {
	Line    int    // line number, starting at 1
	Host    string // instance ID
	KeyType string // e.g. ssh-ed25519
}

// Plan is a cleanup preview: which lines will be removed, and how many hashed entries the app cannot attribute.
type Plan struct {
	Remove []Entry
	Hashed int
	out    []byte
}

// Prepare computes the content of data with the entries for ids removed, without writing any file.
//
// It only removes lines whose first field is **exactly** an instance ID; comments, blank lines,
// @cert-authority / @revoked, multi-host entries (i-xxx,other) and hashed entries are kept as is, and line
// order and line endings are unchanged.
func Prepare(data []byte, ids []string) (*Plan, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if !reInstanceID.MatchString(id) {
			return nil, fmt.Errorf("%q is not an instance ID, refusing", id)
		}
		want[id] = true
	}
	p := &Plan{}
	var out bytes.Buffer
	for i, line := range bytes.SplitAfter(data, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		fields := strings.Fields(string(line))
		if len(fields) > 0 && !strings.HasPrefix(fields[0], "#") {
			host := fields[0]
			if strings.HasPrefix(host, "|1|") {
				p.Hashed++
			} else if want[host] {
				e := Entry{Line: i + 1, Host: host}
				if len(fields) > 1 {
					e.KeyType = fields[1]
				}
				p.Remove = append(p.Remove, e)
				continue
			}
		}
		out.Write(line)
	}
	p.out = out.Bytes()
	return p, nil
}

// Forget removes the entries for ids from the known_hosts file at path and returns the plan it executed.
//
// The caller must hold the shared state lock (filelock), since both serve and the CLI may modify this file
// (4.9). When there are entries to remove, it first copies the original to path+BackupSuffix, then replaces
// the file atomically, preserving mode and owner. It writes nothing if the file is missing or there is
// nothing to remove. It never calls ssh-keygen -R.
func Forget(path string, ids []string) (*Plan, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Plan{}, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := Prepare(data, ids)
	if err != nil {
		return nil, err
	}
	if len(p.Remove) == 0 {
		return p, nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if err := atomicfile.Write(path+BackupSuffix, data, fi.Mode().Perm()); err != nil {
		return nil, fmt.Errorf("back up known_hosts: %w", err)
	}
	if err := atomicfile.WritePreserving(path, p.out, 0o600); err != nil {
		return nil, err
	}
	return p, nil
}
