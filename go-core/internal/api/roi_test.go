package api

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lines(n int) string {
	var s []string
	for i := 0; i < n; i++ {
		s = append(s, fmt.Sprintf(`{"id":"L%d","start":[0,0.5],"end":[1,0.5]}`, i))
	}
	return "[" + strings.Join(s, ",") + "]"
}

func zones(n int) string {
	var s []string
	for i := 0; i < n; i++ {
		s = append(s, fmt.Sprintf(`{"id":"Z%d","polygon":[[0,0],[1,0],[1,1]],"direction_deg":null}`, i))
	}
	return "[" + strings.Join(s, ",") + "]"
}

func polygon(n int) string {
	var s []string
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		s = append(s, fmt.Sprintf("[%.4f,%.4f]", 0.5+0.4*math.Cos(a), 0.5+0.4*math.Sin(a)))
	}
	return "[" + strings.Join(s, ",") + "]"
}

func roi(lines, zones, homography string) string {
	return fmt.Sprintf(`{"lines":%s,"zones":%s,"homography":%s}`, lines, zones, homography)
}

const (
	oneLine = `[{"id":"L1","start":[0.0,0.6],"end":[1.0,0.6]}]`
	oneZone = `[{"id":"Z1","polygon":[[0,0.4],[1,0.4],[1,1],[0,1]],"direction_deg":null}]`
	goodH   = `{"src":[[0.1,0.5],[0.9,0.5],[1,1],[0,1]],"dst_m":[[0,0],[7,0],[7,30],[0,30]]}`
)

func zoneDir(d string) string {
	return `[{"id":"Z1","polygon":[[0,0.4],[1,0.4],[1,1],[0,1]],"direction_deg":` + d + `}]`
}

func TestValidateRoiConfig(t *testing.T) {
	contract, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "contracts", "roi_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDefault := `{"lines": [{"id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6]}],
		"zones": [{"id": "Z1", "polygon": [[0.05,0.4],[0.95,0.4],[0.95,0.98],[0.05,0.98]], "direction_deg": null}],
		"homography": null}`

	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		// valid
		{"spec §6.6 example", string(contract), false},
		{"SQL default §7", sqlDefault, false},
		{"homography with metre dst_m > 1", roi(oneLine, oneZone, goodH), false},
		{"direction 0", roi(oneLine, zoneDir("0"), "null"), false},
		{"direction 359.9", roi(oneLine, zoneDir("359.9"), "null"), false},
		{"coords on bounds 0 and 1", roi(`[{"id":"L1","start":[0,0],"end":[1,1]}]`, oneZone, "null"), false},
		{"id max 16 chars with _ and -", roi(`[{"id":"Ab_-0123456789xy","start":[0,0],"end":[1,1]}]`, oneZone, "null"), false},
		{"same id in lines and zones", roi(oneLine, `[{"id":"L1","polygon":[[0,0],[1,0],[1,1]],"direction_deg":null}]`, "null"), false},
		{"8 lines", roi(lines(8), oneZone, "null"), false},
		{"8 zones", roi(oneLine, zones(8), "null"), false},
		{"polygon 3 points", roi(oneLine, `[{"id":"Z1","polygon":`+polygon(3)+`,"direction_deg":null}]`, "null"), false},
		{"polygon 32 points", roi(oneLine, `[{"id":"Z1","polygon":`+polygon(32)+`,"direction_deg":null}]`, "null"), false},

		// invalid
		{"malformed json", `{"lines":[`, true},
		{"duplicate line id", roi(`[{"id":"L1","start":[0,0],"end":[1,1]},{"id":"L1","start":[0,1],"end":[1,0]}]`, oneZone, "null"), true},
		{"duplicate zone id", roi(oneLine, `[{"id":"Z1","polygon":[[0,0],[1,0],[1,1]],"direction_deg":null},{"id":"Z1","polygon":[[0,0],[1,0],[0,1]],"direction_deg":null}]`, "null"), true},
		{"id with space", roi(`[{"id":"L 1","start":[0,0],"end":[1,1]}]`, oneZone, "null"), true},
		{"id empty", roi(`[{"id":"","start":[0,0],"end":[1,1]}]`, oneZone, "null"), true},
		{"id 17 chars", roi(`[{"id":"Ab_-0123456789xyz","start":[0,0],"end":[1,1]}]`, oneZone, "null"), true},
		{"zone id bad char", roi(oneLine, `[{"id":"Z.1","polygon":[[0,0],[1,0],[1,1]],"direction_deg":null}]`, "null"), true},
		{"line coord > 1", roi(`[{"id":"L1","start":[0,0.6],"end":[1.01,0.6]}]`, oneZone, "null"), true},
		{"line coord < 0", roi(`[{"id":"L1","start":[-0.1,0.6],"end":[1,0.6]}]`, oneZone, "null"), true},
		{"polygon coord > 1", roi(oneLine, `[{"id":"Z1","polygon":[[0,0],[1,0],[1,1.5]],"direction_deg":null}]`, "null"), true},
		{"start == end", roi(`[{"id":"L1","start":[0.5,0.5],"end":[0.5,0.5]}]`, oneZone, "null"), true},
		{"polygon 2 points", roi(oneLine, `[{"id":"Z1","polygon":`+polygon(2)+`,"direction_deg":null}]`, "null"), true},
		{"polygon 33 points", roi(oneLine, `[{"id":"Z1","polygon":`+polygon(33)+`,"direction_deg":null}]`, "null"), true},
		{"direction 360", roi(oneLine, zoneDir("360"), "null"), true},
		{"direction negative", roi(oneLine, zoneDir("-1"), "null"), true},
		{"direction as string", roi(oneLine, zoneDir(`"90"`), "null"), true},
		{"homography src 3 points", roi(oneLine, oneZone, `{"src":[[0,0],[1,0],[1,1]],"dst_m":[[0,0],[7,0],[7,30],[0,30]]}`), true},
		{"homography dst_m 5 points", roi(oneLine, oneZone, `{"src":[[0,0],[1,0],[1,1],[0,1]],"dst_m":[[0,0],[7,0],[7,30],[0,30],[1,1]]}`), true},
		{"homography src coord > 1", roi(oneLine, oneZone, `{"src":[[0,0],[1.5,0],[1,1],[0,1]],"dst_m":[[0,0],[7,0],[7,30],[0,30]]}`), true},
		{"9 lines", roi(lines(9), oneZone, "null"), true},
		{"9 zones", roi(oneLine, zones(9), "null"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRoiConfig([]byte(tc.raw))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateRoiConfig() err = %v, wantErr %v\n%s", err, tc.wantErr, tc.raw)
			}
		})
	}
}
