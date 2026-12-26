package digiviews

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The types are the server's. On SQL Server this checks the whole file, and writes it with -update.
func TestTheManifestIsTheServers(t *testing.T) {
	c := shipped(t)
	columns := map[string][]ManifestColumn{}
	rows, err := c.Query(`SELECT v.name, k.name, CASE
			WHEN y.name IN (N'nvarchar', N'nchar') THEN CONCAT(y.name, N'(', k.max_length / 2, N')')
			WHEN y.name IN (N'varchar', N'char') THEN CONCAT(y.name, N'(', k.max_length, N')')
			WHEN y.name IN (N'decimal', N'numeric') THEN CONCAT(y.name, N'(', k.precision, N',', k.scale, N')')
			ELSE y.name END
		FROM sys.views v JOIN sys.columns k ON k.object_id = v.object_id JOIN sys.types y ON y.user_type_id = k.user_type_id
		WHERE v.schema_id = SCHEMA_ID(N'digi') ORDER BY v.name, k.column_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var view string
		var column ManifestColumn
		if err := rows.Scan(&view, &column.Name, &column.Type); err != nil {
			t.Fatal(err)
		}
		columns[view] = append(columns[view], column)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want, err := Shipped.Manifest(columns).JSON()
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("manifest.json", want, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if string(want) != lf(ManifestFile) {
		t.Error("manifest.json is not what the server says of the views: run scripts/test/mssql.sh -update")
	}
}

func lf(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }

// This one needs no server, so a release cannot carry a manifest of other views.
func TestTheManifestIsTheCatalogs(t *testing.T) {
	if *update {
		t.Skip("the file built in is the one before the update")
	}
	m, err := ParseManifest(ManifestFile)
	if err != nil {
		t.Fatal(err)
	}
	columns := map[string][]ManifestColumn{}
	for _, v := range m.Views {
		if len(v.Columns) == 0 {
			t.Errorf("%s has no columns", v.Name)
		}
		columns[v.Name] = v.Columns
	}
	want, err := Shipped.Manifest(columns).JSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != lf(ManifestFile) {
		t.Error("manifest.json is of other views: run scripts/test/mssql.sh -update")
	}
	for _, v := range m.Views {
		if !slices.Contains(v.Keys, KeyViews) {
			t.Errorf("%s does not ask for %s", v.Name, KeyViews)
		}
	}
}

func TestWhatBreaksAReader(t *testing.T) {
	released := func(change func(*Manifest)) Manifest {
		m := Manifest{Format: 1, Version: "1.2.9", SHA256: "a", Views: []ManifestView{
			{Name: "docs", Keys: []string{"digi.account", "digi.views"}, Columns: []ManifestColumn{{"ID", "int"}, {"TFtal", "float"}}},
			{Name: "items", Keys: []string{"digi.views"}, Columns: []ManifestColumn{{"ItemKey", "varchar(20)"}}},
		}}
		change(&m)
		return m
	}
	next := func(change func(*Manifest)) Manifest {
		return released(func(m *Manifest) { m.Version, m.SHA256 = "1.2.10", "b"; change(m) })
	}
	nothing := func(*Manifest) {}
	for name, c := range map[string]struct {
		now  Manifest
		want string
	}{
		"nothing changed":  {released(nothing), ""},
		"a view more":      {next(func(m *Manifest) { m.Views = append(m.Views, ManifestView{Name: "more"}) }), ""},
		"a column more":    {next(func(m *Manifest) { m.Views[0].Columns = append(m.Views[0].Columns, ManifestColumn{"x", "int"}) }), ""},
		"a view gone":      {next(func(m *Manifest) { m.Views = m.Views[:1] }), "the view items is gone"},
		"a column gone":    {next(func(m *Manifest) { m.Views[0].Columns = m.Views[0].Columns[:1] }), "docs.TFtal is gone"},
		"another type":     {next(func(m *Manifest) { m.Views[0].Columns[1].Type = "int" }), "docs.TFtal is int, before float"},
		"a key more":       {next(func(m *Manifest) { m.Views[1].Keys = []string{"digi.item_groups", "digi.views"} }), "items needs the key digi.item_groups"},
		"a key less":       {next(func(m *Manifest) { m.Views[0].Keys = []string{"digi.views"} }), "docs no longer reads the key digi.account"},
		"the same version": {released(func(m *Manifest) { m.SHA256 = "b" }), "version did not go up"},
		"an older version": {next(func(m *Manifest) { m.Version = "1.2.8" }), "version did not go up"},
	} {
		got := c.now.Breaks(released(nothing))
		if (c.want == "") != (len(got) == 0) || len(got) > 1 || (c.want != "" && !strings.Contains(got[0], c.want)) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Before 1.0.0 nobody reads them.
	early := released(func(m *Manifest) { m.Version = "0.9.0" })
	if got := next(func(m *Manifest) { m.Views = nil }).Breaks(early); len(got) != 0 {
		t.Errorf("over 0.9.0: %q", got)
	}
	if got := released(func(m *Manifest) { m.Version, m.SHA256 = "0.9.0", "b" }).Breaks(early); len(got) != 1 {
		t.Errorf("0.9.0 changed in place: %q", got)
	}
}

func TestParseManifest(t *testing.T) {
	good, _ := json.Marshal(Manifest{Format: 1, Version: "1.0.0", Views: []ManifestView{{Name: "a"}}})
	if _, err := ParseManifest(good); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "{}", `{"format":2,"version":"1.0.0","views":[{}]}`, `{"format":1,"version":"x","views":[{}]}`, `{"format":1,"version":"1.0.0"}`} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("%q passes", bad)
		}
	}
}
