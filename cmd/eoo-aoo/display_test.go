package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDisplayModeCLI(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "one.csv")
	if err := os.WriteFile(in, []byte("lon,lat\n-42,-18\n"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var report []byte
	for _, mode := range []string{"default", "adaptive", "detailed"} {
		out, maps, html := filepath.Join(dir, mode+".json"), filepath.Join(dir, mode), filepath.Join(dir, mode+".html")
		args := []string{"calc", "--in", in, "--out", out, "--html", html}
		if mode != "default" {
			args = append(args, "--geojson-mode", mode)
		}
		if mode != "adaptive" {
			args = append(args, "--geojson-dir", maps)
		}
		if err := run(args); err != nil {
			t.Fatal(err)
		}
		if mode == "default" {
			report = read(out)
		} else if !bytes.Equal(report, read(out)) {
			t.Fatal("display mode changed the analysis report")
		}
		if mode == "adaptive" {
			if !bytes.Equal(read(html), read(filepath.Join(dir, "default.html"))) {
				t.Fatal("HTML-only adaptive export differs from default")
			}
			continue
		}
		aoo := read(filepath.Join(maps, "aoo.geojson"))
		embedded, _ := json.Marshal(string(aoo))
		if !bytes.Contains(read(html), embedded) {
			t.Fatal("HTML does not embed the selected GeoJSON")
		}
		var cells struct {
			Features []struct {
				Geometry struct{ Coordinates [][][2]float64 }
			}
		}
		var hull struct{ Features []json.RawMessage }
		if err := json.Unmarshal(aoo, &cells); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(read(filepath.Join(maps, "eoo.geojson")), &hull); err != nil {
			t.Fatal(err)
		}
		want := 5
		if mode == "detailed" {
			want = 33
		}
		if len(hull.Features) != 0 || len(cells.Features) != 1 || len(cells.Features[0].Geometry.Coordinates[0]) != want {
			t.Fatalf("unexpected one-point export for %s", mode)
		}
	}
	for _, args := range [][]string{
		{"calc", "--geojson-mode", "invalid", "--geojson-dir", filepath.Join(dir, "invalid")},
		{"calc", "--geojson-mode", "adaptive"},
		{"batch", "--geojson-mode", "detailed"},
		{"compare", "--geojson-mode", "standard"},
	} {
		if err := run(append(args, "--in", in)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
