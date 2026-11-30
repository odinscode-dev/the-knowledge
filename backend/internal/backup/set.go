package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	setPrefix    = "ks-"
	setTimeFmt   = "20060102T150405Z"
	partialSufix = ".partial"

	// Files inside a set.
	GlobalsFile     = "globals.sql"
	MainDumpFile    = "main.dump"
	GraphDumpFile   = "graph.dump"
	FilesArchive    = "files.tar.gz"
	DBConfigArchive = "db-config.tar.gz"
	ConfigFile      = "config.env"
	// The secrets of a set are sealed (NewSealBox); sets from before that hold the
	// plain names above and stay readable.
	ConfigFileSealed      = "config.env.enc"
	DBConfigArchiveSealed = "db-config.tar.gz.enc"
	ManifestFile          = "manifest.json"
)

// SetName is the directory name of the set started at t.
func SetName(t time.Time) string { return setPrefix + t.UTC().Format(setTimeFmt) }

// ParseSetName reports the start time encoded in a set directory name; ok is
// false for anything that is not a finished set (other files, ".partial" dirs).
func ParseSetName(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, setPrefix) {
		return time.Time{}, false
	}
	t, err := time.Parse(setTimeFmt, strings.TrimPrefix(name, setPrefix))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// FileInfo is one file of a set with its checksum.
type FileInfo struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes a set. Verification compares the files against it.
type Manifest struct {
	Name       string     `json:"name"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt time.Time  `json:"finished_at"`
	Files      []FileInfo `json:"files"`
	// FileEntries is the number of entries in the stored-files archive.
	FileEntries int `json:"file_entries"`
	// DBConfigEntries is the number of entries in the database-config archive.
	DBConfigEntries int `json:"db_config_entries"`
}

// TotalSize is the sum of the set's file sizes.
func (m Manifest) TotalSize() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// HasFile reports whether the set contains the named file.
func (m Manifest) HasFile(name string) bool {
	for _, f := range m.Files {
		if f.Name == name {
			return true
		}
	}
	return false
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// writeManifest hashes every regular file in dir (except the manifest itself)
// and writes manifest.json.
func writeManifest(dir string, m Manifest) (Manifest, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return m, err
	}
	m.Files = nil
	for _, e := range entries {
		if e.IsDir() || e.Name() == ManifestFile {
			continue
		}
		sum, size, err := hashFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return m, fmt.Errorf("hash %s: %w", e.Name(), err)
		}
		m.Files = append(m.Files, FileInfo{Name: e.Name(), Size: size, SHA256: sum})
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Name < m.Files[j].Name })
	return m, saveManifest(dir, m)
}

// saveManifest writes manifest.json as it is, without re-hashing anything.
func saveManifest(dir string, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o600)
}

// ReadManifest reads a set's manifest.
func ReadManifest(dir string) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	return m, json.Unmarshal(raw, &m)
}

// SetSummary is one finished set as the list and the dashboard show it.
type SetSummary struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	SizeBytes int64     `json:"size_bytes"`
	// HasFiles/HasGraph say which parts the set contains.
	HasFiles bool `json:"has_files"`
	HasGraph bool `json:"has_graph"`
}

// ListSets returns the finished sets under root, newest first. A directory
// whose manifest cannot be read is skipped, not fatal: one damaged set must not
// hide the others (Verify reports it).
func ListSets(root string) ([]SetSummary, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []SetSummary
	for _, e := range entries {
		t, ok := ParseSetName(e.Name())
		if !ok || !e.IsDir() {
			continue
		}
		m, err := ReadManifest(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, SetSummary{
			Name: e.Name(), CreatedAt: t, SizeBytes: m.TotalSize(),
			HasFiles: m.HasFile(FilesArchive), HasGraph: m.HasFile(GraphDumpFile),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}
