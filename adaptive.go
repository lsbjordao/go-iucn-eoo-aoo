package eooaoo

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/airbusgeo/godal"
)

// Work only on a copy of the display layer. GDAL still performs the final
// reprojection, RFC 7946 cutting, winding and coordinate serialization.
func adaptiveLayer(dst *godal.Dataset, src godal.Layer) error {
	layer, err := dst.CopyLayer(src, src.Name())
	if err != nil {
		return err
	}
	sr := layer.SpatialRef()
	defer sr.Close()
	wgs, err := godal.NewSpatialRefFromEPSG(4326)
	if err != nil {
		return err
	}
	defer wgs.Close()
	toWGS, err := godal.NewTransform(sr, wgs)
	if err != nil {
		return err
	}
	defer toWGS.Close()
	toPlane, err := godal.NewTransform(wgs, sr)
	if err != nil {
		return err
	}
	defer toPlane.Close()
	d := displayDensifier{toWGS, toPlane}
	layer.ResetReading()
	for f := layer.NextFeature(); f != nil; f = layer.NextFeature() {
		err = d.updatePolygon(f, sr)
		if err == nil {
			err = layer.UpdateFeature(f)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	layer.ResetReading()
	return nil
}

const (
	displayToleranceM = 1
	displayMinStepM   = 250
	displayMaxStepM   = 50000
)

type displayDensifier struct {
	toWGS, toPlane *godal.Transform
}

func (d displayDensifier) updatePolygon(f *godal.Feature, sr *godal.SpatialRef) error {
	g := f.Geometry()
	defer g.Close()
	b, err := g.WKB()
	if err != nil {
		return err
	}
	// godal exports little-endian ISO WKB. WriteGeoPackage emits only 2D
	// polygons with a single closed exterior ring. Never discard other rings.
	le := binary.LittleEndian
	if len(b) < 13+4*16 || b[0] != 1 || le.Uint32(b[1:]) != 3 || le.Uint32(b[5:]) != 1 ||
		uint64(le.Uint32(b[9:]))*16 != uint64(len(b)-13) {
		return fmt.Errorf("adaptive export requires a single-ring 2D polygon")
	}
	var ring []xy
	var prev xy
	for i := 13; i < len(b); i += 16 {
		p := xy{math.Float64frombits(le.Uint64(b[i:])), math.Float64frombits(le.Uint64(b[i+8:]))}
		if i > 13 {
			ring, err = d.edge(ring, prev, p)
			if err != nil {
				return err
			}
		}
		prev = p
	}
	if ring[0] != prev {
		return fmt.Errorf("unclosed polygon in display layer")
	}
	geom, err := godal.NewGeometryFromWKT(polygonWKT(ring), sr)
	if err != nil {
		return err
	}
	defer geom.Close()
	return f.SetGeometry(geom)
}

// edge emits the start and any inserted vertices. The next edge provides
// the endpoint, and polygonWKT closes the ring. Always divide long edges
// before testing longitude continuity. Keep the old 250 m resolution as a
// conservative stopping point at projection seams and around the poles.
func (d displayDensifier) edge(out []xy, a, b xy) ([]xy, error) {
	length := math.Hypot(b.x-a.x, b.y-a.y)
	if !finite(length) {
		return nil, fmt.Errorf("invalid projected edge length")
	}
	if length <= displayMinStepM {
		return append(out, a), nil
	}
	if length <= displayMaxStepM {
		ok, err := d.withinTolerance(a, b)
		if err != nil {
			return nil, err
		}
		if ok {
			return append(out, a), nil
		}
	}
	mid := xy{(a.x + b.x) / 2, (a.y + b.y) / 2}
	if mid == a || mid == b {
		return nil, fmt.Errorf("cannot subdivide projected edge")
	}
	out, err := d.edge(out, a, mid)
	if err != nil {
		return nil, err
	}
	return d.edge(out, mid, b)
}

// Compare a linear WGS84 GeoJSON chord against the projected edge in metres.
// Quarter points also catch S-shaped curves whose midpoint has little error.
func (d displayDensifier) withinTolerance(a, b xy) (bool, error) {
	x, y := []float64{a.x, b.x}, []float64{a.y, b.y}
	if err := d.toWGS.TransformEx(x, y, nil, nil); err != nil {
		return false, err
	}
	if math.Abs(x[0]-x[1]) > 180 {
		return false, nil
	}
	lon, lat := make([]float64, 3), make([]float64, 3)
	for i := range lon {
		t := float64(i+1) / 4
		lon[i], lat[i] = x[0]+t*(x[1]-x[0]), y[0]+t*(y[1]-y[0])
	}
	if err := d.toPlane.TransformEx(lon, lat, nil, nil); err != nil {
		return false, err
	}
	for i := range lon {
		t := float64(i+1) / 4
		errM := math.Hypot(lon[i]-(a.x+t*(b.x-a.x)), lat[i]-(a.y+t*(b.y-a.y)))
		if !finite(errM) {
			return false, fmt.Errorf("invalid projected display coordinate")
		}
		if errM > displayToleranceM {
			return false, nil
		}
	}
	return true, nil
}
