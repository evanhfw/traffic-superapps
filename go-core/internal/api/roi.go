package api

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// ValidateRoiConfig validates a raw roi_config JSON document against spec §6.6.
// A non-nil error means the API must answer HTTP 400.
func ValidateRoiConfig(raw []byte) error {
	var cfg roiConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("roi_config: malformed json: %w", err)
	}

	if len(cfg.Lines) > 8 {
		return fmt.Errorf("roi_config: at most 8 lines allowed, got %d", len(cfg.Lines))
	}
	if len(cfg.Zones) > 8 {
		return fmt.Errorf("roi_config: at most 8 zones allowed, got %d", len(cfg.Zones))
	}

	lineIDs := make(map[string]struct{}, len(cfg.Lines))
	for i := range cfg.Lines {
		l := &cfg.Lines[i]
		if !roiIDPattern.MatchString(l.ID) {
			return fmt.Errorf("roi_config: line %d has invalid id %q", i, l.ID)
		}
		if _, dup := lineIDs[l.ID]; dup {
			return fmt.Errorf("roi_config: duplicate line id %q", l.ID)
		}
		lineIDs[l.ID] = struct{}{}
		if !roiPoint0to1(l.Start) || !roiPoint0to1(l.End) {
			return fmt.Errorf("roi_config: line %q has coordinate outside 0..1", l.ID)
		}
		if l.Start[0] == l.End[0] && l.Start[1] == l.End[1] {
			return fmt.Errorf("roi_config: line %q has start == end", l.ID)
		}
	}

	zoneIDs := make(map[string]struct{}, len(cfg.Zones))
	for i := range cfg.Zones {
		z := &cfg.Zones[i]
		if !roiIDPattern.MatchString(z.ID) {
			return fmt.Errorf("roi_config: zone %d has invalid id %q", i, z.ID)
		}
		if _, dup := zoneIDs[z.ID]; dup {
			return fmt.Errorf("roi_config: duplicate zone id %q", z.ID)
		}
		zoneIDs[z.ID] = struct{}{}
		if len(z.Polygon) < 3 || len(z.Polygon) > 32 {
			return fmt.Errorf("roi_config: zone %q polygon must have 3..32 points, got %d", z.ID, len(z.Polygon))
		}
		for _, p := range z.Polygon {
			if !roiPoint0to1(p) {
				return fmt.Errorf("roi_config: zone %q has coordinate outside 0..1", z.ID)
			}
		}
		if z.DirectionDeg != nil && (*z.DirectionDeg < 0 || *z.DirectionDeg >= 360) {
			return fmt.Errorf("roi_config: zone %q direction_deg must be in [0,360)", z.ID)
		}
	}

	if h := cfg.Homography; h != nil {
		if len(h.Src) != 4 || len(h.DstM) != 4 {
			return fmt.Errorf("roi_config: homography needs exactly 4 src and 4 dst_m points")
		}
		for _, p := range h.Src {
			if !roiPoint0to1(p) {
				return fmt.Errorf("roi_config: homography src coordinate outside 0..1")
			}
		}
		for _, p := range h.DstM {
			if len(p) != 2 {
				return fmt.Errorf("roi_config: homography dst_m point must have 2 coordinates")
			}
		}
	}

	return nil
}

var roiIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

type roiConfig struct {
	Lines      []roiLine      `json:"lines"`
	Zones      []roiZone      `json:"zones"`
	Homography *roiHomography `json:"homography"`
}

type roiLine struct {
	ID    string    `json:"id"`
	Start []float64 `json:"start"`
	End   []float64 `json:"end"`
}

type roiZone struct {
	ID           string      `json:"id"`
	Polygon      [][]float64 `json:"polygon"`
	DirectionDeg *float64    `json:"direction_deg"`
}

type roiHomography struct {
	Src  [][]float64 `json:"src"`
	DstM [][]float64 `json:"dst_m"`
}

func roiPoint0to1(p []float64) bool {
	return len(p) == 2 && p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1
}
