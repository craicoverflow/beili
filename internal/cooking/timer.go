package cooking

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Timer is a cooking time mentioned in a step.
type Timer struct {
	// Seconds is the time to count down. For a range it is the lower end, when
	// the food should first be checked.
	Seconds int
}

// maxTimer leaves out times nobody sets a kitchen timer for.
const maxTimer = 24 * 60 * 60

const (
	numberPattern = `(?:\d+\s*[½¼¾⅓⅔]|\d+(?:\.\d+)?|[½¼¾⅓⅔]|half\s+an?|an?|another|one|two|three|four|five|six|seven|eight|nine|ten|fifteen|twenty|thirty)`
	unitPattern   = `(hours?|hrs?|minutes?|mins?|seconds?|secs?)`
)

// timerRe groups: number (1), upper end of a range (2), unit (3), then an
// optional smaller part, as in "1 hour 30 minutes": number (4), unit (5).
var timerRe = regexp.MustCompile(`(?i)(?:^|[^\w.])(` + numberPattern + `)(?:\s*(?:-|–|—|to|or)\s*(` + numberPattern + `))?[\s-]*` + unitPattern +
	`(?:,?\s+(?:and\s+)?(\d+)[\s-]*(minutes?|mins?|seconds?|secs?))?\b`)

var numberWords = map[string]float64{
	"a": 1, "an": 1, "another": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
	"six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30,
}

var fractions = map[string]float64{"½": 0.5, "¼": 0.25, "¾": 0.75, "⅓": 1.0 / 3, "⅔": 2.0 / 3}

func findTimers(text string) []mark {
	var marks []mark
	for _, g := range timerRe.FindAllStringSubmatchIndex(text, -1) {
		group := func(n int) string {
			if g[2*n] < 0 {
				return ""
			}
			return text[g[2*n]:g[2*n+1]]
		}
		secs := parseNumber(group(1)) * unitSeconds(group(3))
		if group(4) != "" {
			secs += parseNumber(group(4)) * unitSeconds(group(5))
		}
		total := int(math.Round(secs))
		if total <= 0 || total > maxTimer {
			continue
		}
		marks = append(marks, mark{start: g[2], end: g[1], timer: &Timer{Seconds: total}})
	}
	return marks
}

func unitSeconds(unit string) float64 {
	switch strings.ToLower(unit)[0] {
	case 'h':
		return 60 * 60
	case 'm':
		return 60
	default:
		return 1
	}
}

func parseNumber(s string) float64 {
	s = strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(s, "half") {
		return 0.5
	}
	if v, ok := numberWords[s]; ok {
		return v
	}
	total := 0.0
	for glyph, v := range fractions {
		if before, ok := strings.CutSuffix(s, glyph); ok {
			s, total = strings.TrimSpace(before), v
			break
		}
	}
	whole, _ := strconv.ParseFloat(s, 64)
	return whole + total
}
