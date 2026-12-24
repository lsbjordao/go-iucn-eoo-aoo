package eooaoo

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/airbusgeo/godal"
)

func TestGeoJSONDisplayModes(t *testing.T) {
	r := mustCalc(t, []Point{{X: -45, Y: -10}, {X: -40, Y: -15}, {X: -42, Y: -12}}, Config{})
	dir := t.TempDir()
	path := filepath.Join(dir, "analysis.gpkg")
	if err := WriteGeoPackage(path, r); err != nil {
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
	before := read(path)
	invalid := filepath.Join(dir, "invalid")
	if err := ExportGeoJSONWithMode(path, invalid, "unknown"); err == nil {
		t.Fatal("invalid display mode accepted")
	}
	if _, err := os.Stat(invalid); !os.IsNotExist(err) {
		t.Fatal("invalid mode created output")
	}

	var occurrences []byte
	hullSize := map[GeoJSONMode]int{}
	for _, mode := range []GeoJSONMode{GeoJSONAdaptive, GeoJSONDetailed, GeoJSONStandard, GeoJSONLightweight} {
		out := filepath.Join(dir, string(mode))
		if err := ExportGeoJSONWithMode(path, out, mode); err != nil {
			t.Fatal(err)
		}
		points := read(filepath.Join(out, "occurrences.geojson"))
		if occurrences != nil && !bytes.Equal(occurrences, points) {
			t.Fatal("display mode changed occurrence points")
		}
		occurrences = points
		for _, name := range []string{"aoo", "eoo"} {
			var fc struct {
				Features []struct {
					Properties map[string]float64
					Geometry   struct{ Coordinates [][][2]float64 }
				}
			}
			if err := json.Unmarshal(read(filepath.Join(out, name+".geojson")), &fc); err != nil {
				t.Fatal(err)
			}
			if name == "aoo" && len(fc.Features) != r.AOO.OccupiedCells || name == "eoo" && len(fc.Features) != 1 {
				t.Fatalf("%s: wrong %s feature count", mode, name)
			}
			for _, f := range fc.Features {
				ring := f.Geometry.Coordinates[0]
				if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
					t.Fatalf("%s: invalid %s ring", mode, name)
				}
				if name == "eoo" {
					hullSize[mode] = len(ring)
					continue
				}
				want := 5
				if mode == GeoJSONDetailed {
					want = 33
				}
				if len(ring) != want || f.Properties["area_km2"] != 4 {
					t.Fatalf("%s: unexpected cell with %d positions and properties %v", mode, len(ring), f.Properties)
				}
			}
		}
	}
	if hullSize[GeoJSONAdaptive] <= 4 || hullSize[GeoJSONAdaptive] >= hullSize[GeoJSONDetailed] ||
		hullSize[GeoJSONDetailed] <= hullSize[GeoJSONStandard] || hullSize[GeoJSONStandard] <= hullSize[GeoJSONLightweight] {
		t.Fatal("unexpected EOO position counts", hullSize)
	}
	if !bytes.Equal(before, read(path)) {
		t.Fatal("display export modified the GeoPackage")
	}
}

func TestAdaptiveEdgeSamples(t *testing.T) {
	for _, strategy := range []string{ProjectionLocalLAEA, ProjectionIUCNCEA} {
		t.Run(strategy, func(t *testing.T) {
			sr, _, _, err := analysisRef(strategy, [2]float64{-45, -15})
			if err != nil {
				t.Fatal(err)
			}
			defer sr.Close()
			wgs, err := godal.NewSpatialRefFromEPSG(4326)
			if err != nil {
				t.Fatal(err)
			}
			defer wgs.Close()
			toWGS, err := godal.NewTransform(sr, wgs)
			if err != nil {
				t.Fatal(err)
			}
			defer toWGS.Close()
			toPlane, err := godal.NewTransform(wgs, sr)
			if err != nil {
				t.Fatal(err)
			}
			defer toPlane.Close()
			d := displayDensifier{toWGS, toPlane}
			a, b := xy{0, 1300000}, xy{1300000, 3200000}
			vertices, err := d.edge(nil, a, b)
			if err != nil {
				t.Fatal(err)
			}
			vertices = append(vertices, b)
			if len(vertices) <= 2 || vertices[0] != a {
				t.Fatal("missing start or subdivisions")
			}
			for i, v := range vertices[1:] {
				u := vertices[i]
				x, y := []float64{u.x, v.x}, []float64{u.y, v.y}
				if err := toWGS.TransformEx(x, y, nil, nil); err != nil {
					t.Fatal(err)
				}
				var lon, lat [15]float64
				for j := range lon {
					f := float64(j+1) / 16
					lon[j], lat[j] = x[0]+f*(x[1]-x[0]), y[0]+f*(y[1]-y[0])
				}
				if err := toPlane.TransformEx(lon[:], lat[:], nil, nil); err != nil {
					t.Fatal(err)
				}
				for j := range lon {
					f := float64(j+1) / 16
					delta := math.Hypot(lon[j]-u.x-f*(v.x-u.x), lat[j]-u.y-f*(v.y-u.y))
					if !finite(delta) || delta > 1 {
						t.Fatalf("segment %d deviation %g m", i, delta)
					}
				}
			}
		})
	}
}

func TestAdaptiveDatelineCell(t *testing.T) {
	r := mustCalc(t, []Point{{X: 179.9999, Y: 10}}, Config{})
	dir := t.TempDir()
	path := filepath.Join(dir, "analysis.gpkg")
	if err := WriteGeoPackage(path, r); err != nil {
		t.Fatal(err)
	}
	if err := ExportGeoJSON(path, filepath.Join(dir, "maps")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "maps", "aoo.geojson"))
	if err != nil {
		t.Fatal(err)
	}
	var cells struct {
		Features []struct {
			Geometry struct {
				Type        string
				Coordinates [][][][2]float64
			}
		}
	}
	if err := json.Unmarshal(b, &cells); err != nil {
		t.Fatal(err)
	}
	if len(cells.Features) != 1 || cells.Features[0].Geometry.Type != "MultiPolygon" || len(cells.Features[0].Geometry.Coordinates) != 2 {
		t.Fatal("expected one cell split across the antimeridian")
	}
	for _, poly := range cells.Features[0].Geometry.Coordinates {
		for _, ring := range poly {
			for i := 1; i < len(ring); i++ {
				if math.Abs(ring[i][0]-ring[i-1][0]) > 180 {
					t.Fatal("unsplit antimeridian edge")
				}
			}
		}
	}
}
