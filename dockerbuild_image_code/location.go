package main

import "strings"

// usStates are the two-letter codes OpenWeather's geocoder understands, but only when
// followed by the country code "US" ("Austin,TX,US"). "Austin, TX" on its own finds nothing.
var usStates = map[string]bool{
	"AL": true, "AK": true, "AZ": true, "AR": true, "CA": true, "CO": true, "CT": true, "DE": true,
	"DC": true, "FL": true, "GA": true, "HI": true, "ID": true, "IL": true, "IN": true, "IA": true,
	"KS": true, "KY": true, "LA": true, "ME": true, "MD": true, "MA": true, "MI": true, "MN": true,
	"MS": true, "MO": true, "MT": true, "NE": true, "NV": true, "NH": true, "NJ": true, "NM": true,
	"NY": true, "NC": true, "ND": true, "OH": true, "OK": true, "OR": true, "PA": true, "RI": true,
	"SC": true, "SD": true, "TN": true, "TX": true, "UT": true, "VT": true, "VA": true, "WA": true,
	"WV": true, "WI": true, "WY": true,
}

// normalizeLocation turns what people type into a query OpenWeather's geocoder accepts:
//
//	"Austin, TX" / "Austin TX" -> "Austin,TX,US"
//	"Chicago, Illinois", "Paris, France", "Tokyo" -> unchanged (already work)
func normalizeLocation(input string) string {
	q := strings.Join(strings.Fields(input), " ") // trim and collapse whitespace
	if q == "" {
		return ""
	}

	parts := strings.Split(q, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}

	switch len(parts) {
	case 2: // "City, ST"
		if state := strings.ToUpper(parts[1]); usStates[state] && parts[0] != "" {
			return parts[0] + "," + state + ",US"
		}
	case 1: // "City ST"
		words := strings.Fields(parts[0])
		if len(words) > 1 {
			if state := strings.ToUpper(words[len(words)-1]); usStates[state] {
				return strings.Join(words[:len(words)-1], " ") + "," + state + ",US"
			}
		}
	}
	return q
}
