package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tkrajina/gpxgo/gpx"
)

const (
	earthRadiusMeters = 6371000.0
	metersPerMile     = 1609.344
	startPointLimit   = 3
	rdpEpsilonMeters  = 5.0
	combinedAuthorTag = "gpx-inspector-combined-v1"
)

type matchedTrack struct {
	filePath      string
	origName      string
	origTrack     gpx.GPXTrack
	outTrack      gpx.GPXTrack
	firstPoint    gpx.GPXPoint
	hasFirstPoint bool
	minDistM      float64 // Closest approach to target point (in meters)
	origLengthM   float64 // Original track length along all points (in meters)
	effectiveLenM float64 // Length used for sorting and title (recomputed if simplified)
	origPoints    int     // Original number of track points across all segments
	outPoints     int     // Output number of track points across all segments
	startTime     time.Time
	hasTime       bool
}

// Haversine formula to calculate the distance in meters between two lat/lon points.
func distanceMeters(lat1, lon1, lat2, lon2 float64) float64 {
	dLat := (lat2 - lat1) * (math.Pi / 180.0)
	dLon := (lon2 - lon1) * (math.Pi / 180.0)

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*(math.Pi/180.0))*math.Cos(lat2*(math.Pi/180.0))*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	return earthRadiusMeters * c
}

// firstTrackPoint returns the first point across all segments of a track, if any exists.
func firstTrackPoint(track gpx.GPXTrack) (gpx.GPXPoint, bool) {
	for _, segment := range track.Segments {
		if len(segment.Points) > 0 {
			return segment.Points[0], true
		}
	}
	return gpx.GPXPoint{}, false
}

func sameStartPoint(a, b gpx.GPXPoint) bool {
	return a.Latitude == b.Latitude &&
		a.Longitude == b.Longitude &&
		a.Timestamp.Equal(b.Timestamp)
}

func trackLabel(filePath, trackName string) string {
	if strings.TrimSpace(trackName) != "" {
		return fmt.Sprintf("%s (%q)", filePath, trackName)
	}
	return filePath
}

// trackLengthMeters computes total distance in meters across all segments and points in a track.
func trackLengthMeters(track gpx.GPXTrack) float64 {
	totalLength := 0.0
	for _, segment := range track.Segments {
		var prev *gpx.GPXPoint
		for i := range segment.Points {
			pt := &segment.Points[i]
			if prev != nil {
				totalLength += distanceMeters(prev.Latitude, prev.Longitude, pt.Latitude, pt.Longitude)
			}
			prev = pt
		}
	}
	return totalLength
}

// trackPointCount returns the total number of points across all segments in a track.
func trackPointCount(track gpx.GPXTrack) int {
	total := 0
	for _, segment := range track.Segments {
		total += len(segment.Points)
	}
	return total
}

// perpendicularDistanceMeters computes the shortest distance in meters from point p
// to the segment defined by endpoints a and b in local meter coordinates.
func perpendicularDistanceMeters(p, a, b gpx.GPXPoint) float64 {
	latRad := p.Latitude * (math.Pi / 180.0)
	cosLat := math.Cos(latRad)

	px := (p.Longitude - a.Longitude) * (math.Pi / 180.0) * earthRadiusMeters * cosLat
	py := (p.Latitude - a.Latitude) * (math.Pi / 180.0) * earthRadiusMeters

	bx := (b.Longitude - a.Longitude) * (math.Pi / 180.0) * earthRadiusMeters * cosLat
	by := (b.Latitude - a.Latitude) * (math.Pi / 180.0) * earthRadiusMeters

	segLenSq := bx*bx + by*by
	if segLenSq == 0 {
		return math.Hypot(px, py)
	}

	t := (px*bx + py*by) / segLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}

	projX := t * bx
	projY := t * by
	return math.Hypot(px-projX, py-projY)
}

// ramerDouglasPeucker simplifies a slice of GPXPoints using the given epsilon in meters.
func ramerDouglasPeucker(points []gpx.GPXPoint, epsilonMeters float64) []gpx.GPXPoint {
	n := len(points)
	if n <= 2 {
		out := make([]gpx.GPXPoint, n)
		copy(out, points)
		return out
	}

	maxDist := -1.0
	index := 0
	start := points[0]
	end := points[n-1]

	for i := 1; i < n-1; i++ {
		d := perpendicularDistanceMeters(points[i], start, end)
		if d > maxDist {
			maxDist = d
			index = i
		}
	}

	if maxDist > epsilonMeters {
		left := ramerDouglasPeucker(points[:index+1], epsilonMeters)
		right := ramerDouglasPeucker(points[index:], epsilonMeters)

		result := make([]gpx.GPXPoint, 0, len(left)+len(right)-1)
		result = append(result, left[:len(left)-1]...)
		result = append(result, right...)
		return result
	}

	return []gpx.GPXPoint{start, end}
}

func simplifyTrack(track gpx.GPXTrack, epsilonMeters float64) gpx.GPXTrack {
	simplified := track
	simplified.Segments = make([]gpx.GPXTrackSegment, len(track.Segments))

	for i, seg := range track.Segments {
		newSeg := seg
		newSeg.Points = ramerDouglasPeucker(seg.Points, epsilonMeters)
		simplified.Segments[i] = newSeg
	}

	return simplified
}

// Inspects a single GPXTrack and returns its minimum distance to the target point
// (using only the first 3 points if startOnly is true), total track length in meters,
// earliest timestamp, and whether any evaluated point matched.
func inspectTrack(track gpx.GPXTrack, targetLat, targetLon, radiusMeters float64, startOnly bool) (matchedTrack, bool) {
	minDist := math.Inf(1)
	var earliest time.Time
	hasTime := false
	matched := false
	checkedPoints := 0

	for _, segment := range track.Segments {
		for i := range segment.Points {
			pt := &segment.Points[i]

			if !pt.Timestamp.IsZero() {
				if !hasTime || pt.Timestamp.Before(earliest) {
					earliest = pt.Timestamp
					hasTime = true
				}
			}

			if !startOnly || checkedPoints < startPointLimit {
				d := distanceMeters(pt.Latitude, pt.Longitude, targetLat, targetLon)
				if d < minDist {
					minDist = d
				}
				if d <= radiusMeters {
					matched = true
				}
				checkedPoints++
			}
		}
	}

	origLen := trackLengthMeters(track)
	ptCount := trackPointCount(track)
	firstPt, hasFirst := firstTrackPoint(track)

	return matchedTrack{
		origName:      track.Name,
		origTrack:     track,
		outTrack:      track,
		firstPoint:    firstPt,
		hasFirstPoint: hasFirst,
		minDistM:      minDist,
		origLengthM:   origLen,
		effectiveLenM: origLen,
		origPoints:    ptCount,
		outPoints:     ptCount,
		startTime:     earliest,
		hasTime:       hasTime,
	}, matched
}

func formatTrackTitle(mt matchedTrack) string {
	miles := mt.effectiveLenM / metersPerMile
	distPart := fmt.Sprintf("%.1fmi", miles)

	if mt.hasTime {
		datePart := mt.startTime.Format("02Jan06")
		return fmt.Sprintf("%s %s", datePart, distPart)
	}

	if mt.origTrack.Name != "" {
		return fmt.Sprintf("%s %s", mt.origTrack.Name, distPart)
	}
	return fmt.Sprintf("Track %s", distPart)
}

func formatSimplifiedDescription(mt matchedTrack) string {
	origMiles := mt.origLengthM / metersPerMile
	simpMiles := mt.effectiveLenM / metersPerMile
	return fmt.Sprintf("Simplified (RDP %.1fm): points %d -> %d, distance %.1fmi -> %.1fmi",
		rdpEpsilonMeters, mt.origPoints, mt.outPoints, origMiles, simpMiles)
}

func hasCombinedAuthorTag(gpxFile *gpx.GPX) bool {
	if gpxFile == nil {
		return false
	}
	return strings.TrimSpace(gpxFile.AuthorName) == combinedAuthorTag
}

func main() {
	latFlag := flag.Float64("lat", 0.0, "Target Latitude (required)")
	lonFlag := flag.Float64("lon", 0.0, "Target Longitude (required)")
	radiusMilesFlag := flag.Float64("radius", 0.1, "Search radius in miles")
	startFlag := flag.Bool("start", false, "Only check start of each track for proximity to target")
	simplifyFlag := flag.Bool("simplify", true, "Simplify tracks using Ramer-Douglas-Peucker")
	waypointNameFlag := flag.String("waypoint", "target location", "Name of the target location waypoint added to combined output")
	dirFlag := flag.String("dir", ".", "Directory to recursively search for GPX files")
	outFlag := flag.String("out", "", "File name to save combined GPX file containing matching tracks (optional)")

	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintln(out, "Find all GPX files with tracks near specified point")
		fmt.Fprintln(out, "Combine matching tracks into a single GPX file")
		fmt.Fprintf(out, "Usage:  %s [options]\n", os.Args[0])
		fmt.Fprintln(out, "options:")
		flag.PrintDefaults()
	}

	flag.Parse()

	if *latFlag == 0.0 && *lonFlag == 0.0 {
		fmt.Fprintln(os.Stderr, "Error: --lat and --lon are required parameters.")
		flag.Usage()
		os.Exit(1)
	}

	radiusMeters := *radiusMilesFlag * metersPerMile

	if *startFlag {
		fmt.Printf("Searching for GPX tracks whose first %d points are within %.2f mi of (%.6f, %.6f) starting from '%s'...\n\n",
			startPointLimit, *radiusMilesFlag, *latFlag, *lonFlag, *dirFlag)
	} else {
		fmt.Printf("Searching for GPX tracks within %.2f mi of (%.6f, %.6f) starting from '%s'...\n\n",
			*radiusMilesFlag, *latFlag, *lonFlag, *dirFlag)
	}

	var matches []matchedTrack

	err := filepath.WalkDir(*dirFlag, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".gpx") {
			gpxFile, parseErr := gpx.ParseFile(path)
			if parseErr != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to parse %s: %v\n", path, parseErr)
				return nil
			}

			if hasCombinedAuthorTag(gpxFile) {
				fmt.Printf("[SKIP] %s (already generated with author tag %q)\n", path, combinedAuthorTag)
				return nil
			}

			for _, trk := range gpxFile.Tracks {
				if mt, ok := inspectTrack(trk, *latFlag, *lonFlag, radiusMeters, *startFlag); ok {
					mt.filePath = path

					var duplicateOf *matchedTrack
					if mt.hasFirstPoint {
						for i := range matches {
							if matches[i].hasFirstPoint && sameStartPoint(mt.firstPoint, matches[i].firstPoint) {
								duplicateOf = &matches[i]
								break
							}
						}
					}

					if duplicateOf != nil {
						fmt.Printf("[DUPLICATE REJECTED] %s duplicates %s (start point: %.6f, %.6f @ %s)\n",
							trackLabel(mt.filePath, mt.origName),
							trackLabel(duplicateOf.filePath, duplicateOf.origName),
							mt.firstPoint.Latitude, mt.firstPoint.Longitude,
							mt.firstPoint.Timestamp.UTC().Format(time.RFC3339))
						continue
					}

					if *simplifyFlag {
						mt.outTrack = simplifyTrack(mt.origTrack, rdpEpsilonMeters)
						mt.effectiveLenM = trackLengthMeters(mt.outTrack)
						mt.outPoints = trackPointCount(mt.outTrack)
						mt.outTrack.Description = formatSimplifiedDescription(mt)
					}
					mt.outTrack.Name = formatTrackTitle(mt)
					matches = append(matches, mt)
				}
			}
		}
		return nil
	})

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error walking directory: %v\n", err)
		os.Exit(1)
	}

	// Sort matching tracks from shortest to longest track length
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].effectiveLenM < matches[j].effectiveLenM
	})

	seenFiles := make(map[string]bool)
	var combinedTracks []gpx.GPXTrack

	for _, m := range matches {
		origMiles := m.origLengthM / metersPerMile
		recomputedMiles := m.effectiveLenM / metersPerMile
		closestMiles := m.minDistM / metersPerMile

		if !seenFiles[m.filePath] {
			seenFiles[m.filePath] = true
			fmt.Printf("[MATCH] %s (orig length: %.1fmi, simplified length: %.1fmi, closest: %.2fmi, title: %q)\n",
				m.filePath, origMiles, recomputedMiles, closestMiles, m.outTrack.Name)
		} else {
			fmt.Printf("        ↳ additional track in %s (orig length: %.1fmi, simplified length: %.1fmi, closest: %.2fmi, title: %q)\n",
				m.filePath, origMiles, recomputedMiles, closestMiles, m.outTrack.Name)
		}

		if *outFlag != "" {
			combinedTracks = append(combinedTracks, m.outTrack)
		}
	}

	fmt.Printf("\nSummary: Found %d matching track(s) across %d GPX file(s).\n", len(matches), len(seenFiles))

	if *outFlag != "" && len(combinedTracks) > 0 {
		targetWaypoint := gpx.GPXPoint{
			Point: gpx.Point{
				Latitude:  *latFlag,
				Longitude: *lonFlag,
			},
			Name: *waypointNameFlag,
		}

		newGPX := gpx.GPX{
			AuthorName: combinedAuthorTag,
			Waypoints:  []gpx.GPXPoint{targetWaypoint},
			Tracks:     combinedTracks,
		}

		xmlData, err := newGPX.ToXml(gpx.ToXmlParams{
			Version: "1.1",
			Indent:  true,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error generating combined GPX XML: %v\n", err)
			os.Exit(1)
		}

		if err := os.WriteFile(*outFlag, xmlData, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error writing combined GPX file to %s: %v\n", *outFlag, err)
			os.Exit(1)
		}

		fmt.Printf("Combined GPX file successfully written to: %s (waypoint=%q, author=%q, simplify=%v)\n",
			*outFlag, *waypointNameFlag, combinedAuthorTag, *simplifyFlag)
	}
}
