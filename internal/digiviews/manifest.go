package digiviews

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Manifest says what a release's views are, for those who write reads for them without a database at hand: the
// DIGI_VIEWS.json asset of a release (cmd/connector-views).
type Manifest struct {
	Format  int            `json:"format"` // 1
	Version string         `json:"version"`
	SHA256  string         `json:"sha256"` // Catalog.Hash
	Schema  string         `json:"schema"`
	Reader  string         `json:"reader"`
	Views   []ManifestView `json:"views"`
}

// ManifestView is one view.
type ManifestView struct {
	Name    string           `json:"name"`
	SHA256  string           `json:"sha256"` // of its CREATE VIEW statement, UTF-8 with LF
	Keys    []string         `json:"keys"`   // the SESSION_CONTEXT keys it needs; without one it gives no row
	Columns []ManifestColumn `json:"columns"`
}

// ManifestColumn is one column, with its SQL Server type. Any may be NULL.
type ManifestColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ManifestFile is the shipped catalog's manifest. The column types are the ones a real server gives the views
// (TestTheManifestIsTheServers writes it), so it is a file and not made at run time.
//
//go:embed manifest.json
var ManifestFile []byte

// Hash names the exact text of a catalog: its version, and every view's name and text in order.
func (c Catalog) Hash() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", c.Version)
	for _, v := range c.Views {
		fmt.Fprintf(h, "%s %d\n%s\n", v.Name, len(v.SQL), v.SQL)
	}
	return hex.EncodeToString(h.Sum(nil))
}

var keyRead = regexp.MustCompile(`SESSION_CONTEXT\(N'([^']+)'\)`)

// Manifest describes the catalog; columns are each view's, by its name, as a server gives them.
func (c Catalog) Manifest(columns map[string][]ManifestColumn) Manifest {
	m := Manifest{Format: 1, Version: c.Version, SHA256: c.Hash(), Schema: Schema, Reader: Reader}
	for _, v := range c.Views {
		sum := sha256.Sum256([]byte(v.SQL))
		var keys []string
		for _, k := range keyRead.FindAllStringSubmatch(v.SQL, -1) {
			keys = append(keys, k[1])
		}
		slices.Sort(keys)
		m.Views = append(m.Views, ManifestView{v.Name, hex.EncodeToString(sum[:]), slices.Compact(keys), columns[v.Name]})
	}
	return m
}

// JSON is the manifest as a release publishes it.
func (m Manifest) JSON() ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetIndent("", " ")
	err := e.Encode(m)
	return b.Bytes(), err
}

// ParseManifest reads a release's manifest.
func ParseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if m.Format != 1 || !versionName.MatchString(m.Version) || len(m.Views) == 0 {
		return m, fmt.Errorf("not a manifest of the Digi views: format %d, version %q, %d views", m.Format, m.Version, len(m.Views))
	}
	return m, nil
}

// Breaks lists what a read written for the older manifest would lose with this one. Views and columns are only added:
// the library of reads and the boxes are upgraded apart, and a box must answer yesterday's reads.
//
// Before 1.0.0 no company has the views, so nothing is lost: only an unchanged version over a changed text is told.
func (m Manifest) Breaks(older Manifest) []string {
	var out []string
	if m.SHA256 != older.SHA256 && compareVersions(m.Version, older.Version) <= 0 {
		out = append(out, fmt.Sprintf("the views changed and the version did not go up: %s, before %s", m.Version, older.Version))
	}
	if strings.HasPrefix(older.Version, "0.") {
		return out
	}
	for _, was := range older.Views {
		i := slices.IndexFunc(m.Views, func(v ManifestView) bool { return v.Name == was.Name })
		if i < 0 {
			out = append(out, "the view "+was.Name+" is gone")
			continue
		}
		now := m.Views[i]
		for _, k := range now.Keys {
			if !slices.Contains(was.Keys, k) {
				out = append(out, was.Name+" needs the key "+k+", which a reader of before does not set")
			}
		}
		for _, k := range was.Keys {
			if !slices.Contains(now.Keys, k) {
				out = append(out, was.Name+" no longer reads the key "+k+": its rows are bound by less")
			}
		}
		for _, c := range was.Columns {
			j := slices.IndexFunc(now.Columns, func(n ManifestColumn) bool { return n.Name == c.Name })
			switch {
			case j < 0:
				out = append(out, "the column "+was.Name+"."+c.Name+" is gone")
			case now.Columns[j].Type != c.Type:
				out = append(out, fmt.Sprintf("the column %s.%s is %s, before %s", was.Name, c.Name, now.Columns[j].Type, c.Type))
			}
		}
	}
	return out
}

// compareVersions orders two x.y.z, which ParseManifest and Check have looked at.
func compareVersions(a, b string) int {
	numbers := func(v string) (n []int) {
		for _, s := range strings.Split(v, ".") {
			i, _ := strconv.Atoi(s)
			n = append(n, i)
		}
		return n
	}
	return slices.Compare(numbers(a), numbers(b))
}
