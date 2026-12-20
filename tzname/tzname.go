// Package tzname normalises the names of IANA time zones before they are stored.
//
// Go reads time zone data that still has the old names ("Asia/Saigon") as links to the current ones, so
// time.LoadLocation accepts them; a database built with a trimmed zone list (a PostgreSQL image without the "backward"
// file) does not, and fails an AT TIME ZONE with `time zone "Asia/Saigon" not recognized`. A browser or a phone still reports
// some of the old names. A service stores the name Normalize returns, so what is stored is always the current one.
package tzname

import (
	"errors"
	"strings"
	"time"
)

// ErrInvalid is a name that is not an IANA time zone of this machine: empty, "Local" (it depends on the machine), too long
// or unknown.
var ErrInvalid = errors.New("tzname: not a time zone")

// maxLen is longer than any IANA name.
const maxLen = 64

// legacy maps the old names that Go knows to the current ones.
var legacy = map[string]string{
	"Asia/Saigon":                      "Asia/Ho_Chi_Minh",
	"Asia/Calcutta":                    "Asia/Kolkata",
	"Asia/Katmandu":                    "Asia/Kathmandu",
	"Asia/Rangoon":                     "Asia/Yangon",
	"Asia/Dacca":                       "Asia/Dhaka",
	"Asia/Thimbu":                      "Asia/Thimphu",
	"Asia/Ulan_Bator":                  "Asia/Ulaanbaatar",
	"Asia/Macao":                       "Asia/Macau",
	"Asia/Istanbul":                    "Europe/Istanbul",
	"Asia/Chongqing":                   "Asia/Shanghai",
	"Asia/Chungking":                   "Asia/Shanghai",
	"Asia/Harbin":                      "Asia/Shanghai",
	"Europe/Kiev":                      "Europe/Kyiv",
	"America/Buenos_Aires":             "America/Argentina/Buenos_Aires",
	"America/Indianapolis":             "America/Indiana/Indianapolis",
	"America/Godthab":                  "America/Nuuk",
	"Atlantic/Faeroe":                  "Atlantic/Faroe",
	"Pacific/Truk":                     "Pacific/Chuuk",
	"Pacific/Ponape":                   "Pacific/Pohnpei",
	"Australia/Canberra":               "Australia/Sydney",
	"Pacific/Samoa":                    "Pacific/Pago_Pago",
	"US/Eastern":                       "America/New_York",
	"US/Central":                       "America/Chicago",
	"US/Mountain":                      "America/Denver",
	"US/Pacific":                       "America/Los_Angeles",
	"Asia/Ujung_Pandang":               "Asia/Makassar",
	"America/Argentina/ComodRivadavia": "America/Argentina/Catamarca",
}

// Legacy lists the old names with the current name of each (a copy), for a migration of what was stored before.
func Legacy() map[string]string {
	out := make(map[string]string, len(legacy))
	for k, v := range legacy {
		out[k] = v
	}
	return out
}

// Canonical is the current name of a zone known by an old one ("Asia/Saigon" gives "Asia/Ho_Chi_Minh"); any other name is
// returned as it is.
func Canonical(name string) string {
	if cur, ok := legacy[name]; ok {
		return cur
	}
	return name
}

// Normalize checks that the name is an IANA time zone this machine knows and returns its current name. The name is not
// trimmed or case-folded: "asia/saigon" is unknown (zone names are case sensitive on most machines and in the database).
func Normalize(name string) (string, error) {
	if name == "" || name == "Local" || len(name) > maxLen || strings.ContainsAny(name, " \t\n\r\x00") {
		return "", ErrInvalid
	}
	if _, err := time.LoadLocation(name); err != nil {
		return "", ErrInvalid
	}
	return Canonical(name), nil
}
