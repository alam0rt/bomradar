package bom

import "math"

const (
	// ImageSize is the width and height of radar images and map layers. The
	// radar is at the centre.
	ImageSize = 512
	kmPerDeg  = 111.2 // of latitude
)

// KmPerPixel is the scale of the view's images.
func (v View) KmPerPixel() float64 { return float64(v.RangeKm) / (ImageSize / 2) }

// Pixel converts a position to image coordinates, which may fall outside the
// image. The Bureau's maps are azimuthal equidistant: distances and bearings
// from the radar, at the centre, are true.
func (p Product) Pixel(lat, lon float64) (x, y float64) {
	km, bearing := p.Distance(lat, lon)
	sin, cos := math.Sincos(bearing * math.Pi / 180)
	return ImageSize/2 + km*sin/p.KmPerPixel(), ImageSize/2 - km*cos/p.KmPerPixel()
}

// Distance returns the great-circle distance in km from the site to a
// position, and the initial bearing in degrees.
func (s Site) Distance(lat, lon float64) (km, bearing float64) {
	const rad = math.Pi / 180
	la1, la2, dLon := s.Lat*rad, lat*rad, (lon-s.Lon)*rad
	a := math.Pow(math.Sin((la2-la1)/2), 2) + math.Cos(la1)*math.Cos(la2)*math.Pow(math.Sin(dLon/2), 2)
	km = 2 * 6371 * math.Asin(math.Sqrt(a))
	y := math.Sin(dLon) * math.Cos(la2)
	x := math.Cos(la1)*math.Sin(la2) - math.Sin(la1)*math.Cos(la2)*math.Cos(dLon)
	return km, math.Mod(math.Atan2(y, x)/rad+360, 360)
}

// Compass names the nearest of the eight compass points to a bearing.
func Compass(bearing float64) string {
	points := [...]string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}
	return points[int(math.Round(bearing/45))%8]
}

// Neighbour is a radar near another one.
type Neighbour struct {
	Site
	Km        float64
	Direction string
}

// Nearby returns the closest main radar in each compass direction, leaving
// out directions with none within 700 km.
func (s Site) Nearby() []Neighbour {
	closest := map[string]Neighbour{}
	for _, o := range Sites {
		if o.ID == s.ID || o.Backup {
			continue
		}
		km, bearing := s.Distance(o.Lat, o.Lon)
		dir := Compass(bearing)
		if n, ok := closest[dir]; km <= 700 && (!ok || km < n.Km) {
			closest[dir] = Neighbour{o, km, dir}
		}
	}
	var out []Neighbour
	for _, dir := range []string{"NW", "N", "NE", "W", "E", "SW", "S", "SE"} {
		if n, ok := closest[dir]; ok {
			out = append(out, n)
		}
	}
	return out
}
