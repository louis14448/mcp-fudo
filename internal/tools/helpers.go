package tools

import (
	"fmt"
	"sync"
	"time"
	_ "time/tzdata" // America/Santiago without a system tz database
)

// fudoTimeLayout is the UTC timestamp format FUDO expects in t1/t2 filters.
const fudoTimeLayout = "2006-01-02T15:04:05.000Z"

// santiagoLocation is the restaurant's zone, loaded once. The time/tzdata
// import makes it load on any system, so a failure here is a build defect.
var santiagoLocation = sync.OnceValue(func() *time.Location {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		panic("embedded tz database lacks America/Santiago: " + err.Error())
	}
	return loc
})

// parseDate parses a YYYY-MM-DD tool parameter.
func parseDate(date string) (time.Time, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: expected YYYY-MM-DD", date)
	}
	return d, nil
}

// santiagoDayStart returns the first instant of the calendar day of d in
// Santiago, daylight saving aware (UTC-4 in winter, UTC-3 in summer).
func santiagoDayStart(d time.Time) time.Time {
	loc := santiagoLocation()
	start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	y, m, day := start.Date()
	if y != d.Year() || m != d.Month() || day != d.Day() {
		// Local midnight falls in the gap where clocks jump forward: time.Date
		// normalised it into the previous day. The day starts at the jump.
		_, end := start.ZoneBounds()
		start = end
	}
	return start
}

// dayRange turns inclusive YYYY-MM-DD dates t1 and t2 into the half-open
// FUDO range [start of t1, start of the day after t2). Every dated tool goes
// through it, so the end day is always included.
func dayRange(t1, t2 string) (from, to time.Time, err error) {
	start, err := parseDate(t1)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := parseDate(t2)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("t2 %s is before t1 %s", t2, t1)
	}
	return santiagoDayStart(start).UTC(), santiagoDayStart(end.AddDate(0, 0, 1)).UTC(), nil
}

// fudoDayRange is dayRange formatted for the FUDO t1/t2 query parameters.
func fudoDayRange(t1, t2 string) (string, string, error) {
	from, to, err := dayRange(t1, t2)
	if err != nil {
		return "", "", err
	}
	return from.Format(fudoTimeLayout), to.Format(fudoTimeLayout), nil
}

// dateParamsRange reads the required t1/t2 tool parameters as an inclusive
// day range, formatted for FUDO.
func dateParamsRange(params map[string]any) (string, string, error) {
	return fudoDayRange(stringParam(params, "t1"), stringParam(params, "t2"))
}

func stringParam(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return v
}

// resolveJSONAPI flattens JSON:API relationships into each data item.
func resolveJSONAPI(doc jsonAPIDoc) []map[string]any {
	lookup := make(map[string]map[string]any, len(doc.Included))
	for _, inc := range doc.Included {
		lookup[inc.Type+":"+inc.ID] = inc.Attributes
	}

	result := make([]map[string]any, len(doc.Data))
	for i, item := range doc.Data {
		flat := make(map[string]any, len(item.Attributes)+len(item.Relationships)+1)
		flat["id"] = item.ID
		for k, v := range item.Attributes {
			flat[k] = v
		}
		for relName, rel := range item.Relationships {
			switch relData := rel.Data.(type) {
			case map[string]any: // to-one
				if attrs, found := lookup[jsonAPIKey(relData)]; found {
					flat[relName] = attrs
				}
			case []any: // to-many, for example payments
				resolved := make([]map[string]any, 0, len(relData))
				for _, ref := range relData {
					refMap, ok := ref.(map[string]any)
					if !ok {
						continue
					}
					if attrs, found := lookup[jsonAPIKey(refMap)]; found {
						resolved = append(resolved, attrs)
					}
				}
				flat[relName] = resolved
			}
		}
		result[i] = flat
	}
	return result
}

// jsonAPIKey is the lookup key of a JSON:API resource identifier.
func jsonAPIKey(ref map[string]any) string {
	t, _ := ref["type"].(string)
	id, _ := ref["id"].(string)
	return t + ":" + id
}

// JSON:API wire types — used only within this package.
type jsonAPIDoc struct {
	Data     []jsonAPIResource `json:"data"`
	Included []jsonAPIResource `json:"included"`
	Meta     struct {
		Total int `json:"total"`
		Page  int `json:"page"`
		Size  int `json:"size"`
	} `json:"meta"`
}

type jsonAPIResource struct {
	Type          string                     `json:"type"`
	ID            string                     `json:"id"`
	Attributes    map[string]any             `json:"attributes"`
	Relationships map[string]jsonAPIRelation `json:"relationships"`
}

type jsonAPIRelation struct {
	Data any `json:"data"`
}
