package eventrule

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/huponx/gocommon/lunarvi"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

type vectorRule struct {
	Freq       string `json:"freq"`
	Interval   int    `json:"interval"`
	Weekdays   uint8  `json:"weekdays"`
	SetPos     int    `json:"set_pos"`
	Count      int    `json:"count"`
	Until      string `json:"until"`
	Lunar      bool   `json:"lunar"`
	LeapPolicy string `json:"leap_policy"`
	Day30      string `json:"day30"`
}

type vector struct {
	Name  string     `json:"name"`
	Rule  vectorRule `json:"rule"`
	Start string     `json:"start"`
	From  string     `json:"from"`
	To    string     `json:"to"`
	Want  []string   `json:"want"`
}

func (v vectorRule) rule() Rule {
	r := Rule{Freq: Freq(v.Freq), Interval: v.Interval, Weekdays: v.Weekdays, SetPos: v.SetPos, Count: v.Count, Lunar: v.Lunar,
		LeapPolicy: lunarvi.LeapPolicy(v.LeapPolicy), Day30: lunarvi.Day30Policy(v.Day30)}
	if v.Until != "" {
		r.Until = d(v.Until)
	}
	return r
}

// The vectors are shared with the TypeScript twin (web/packages/agenda-engine/src/rule-vectors.json): the same file.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []vector
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		got, err := Expand(v.Rule.rule(), d(v.Start), d(v.From), d(v.To), 0)
		if err != nil {
			t.Errorf("%s: %v", v.Name, err)
			continue
		}
		var s []string
		for _, x := range got {
			s = append(s, x.Format("2006-01-02"))
		}
		if !reflect.DeepEqual(s, v.Want) {
			t.Errorf("%s:\n got  %v\n want %v", v.Name, s, v.Want)
		}
	}
}

func TestLimitAndValidate(t *testing.T) {
	got, err := Expand(Rule{Freq: Daily}, d("2024-01-01"), d("2024-01-01"), d("2030-01-01"), 5)
	if err != nil || len(got) != 5 {
		t.Fatalf("limit: %v %v", got, err)
	}
	for _, r := range []Rule{{Freq: "hourly"}, {Freq: Daily, Interval: -1}, {Freq: Daily, Lunar: true}, {Freq: Weekly, Weekdays: 200}, {Freq: Monthly, SetPos: 5}, {Freq: Monthly, Lunar: true, SetPos: 1}} {
		if r.Validate() == nil {
			t.Errorf("%+v is accepted", r)
		}
	}
}

func TestStartIsAlwaysFirst(t *testing.T) {
	// the start is on a Tuesday but the rule says Monday: the start still counts
	got, _ := Expand(Rule{Freq: Weekly, Weekdays: 2}, d("2024-01-02"), d("2024-01-01"), d("2024-01-15"), 0)
	want := []time.Time{d("2024-01-02"), d("2024-01-08"), d("2024-01-15")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSetPosOf(t *testing.T) {
	cases := map[string]int{"2024-01-01": 1, "2024-01-08": 2, "2024-01-22": 4, "2024-01-29": -1, "2024-02-26": -1, "2024-02-19": 3}
	for s, want := range cases {
		if got := SetPosOf(d(s)); got != want {
			t.Errorf("%s = %d, want %d", s, got, want)
		}
	}
}

func TestWindowEqualsFullWalk(t *testing.T) {
	// jumping into the middle gives the same dates as walking from the start
	rules := []Rule{{Freq: Daily, Interval: 3}, {Freq: Weekly, Weekdays: 42, Interval: 2}, {Freq: Monthly}, {Freq: Monthly, SetPos: 3}, {Freq: Yearly}, {Freq: Monthly, Lunar: true}, {Freq: Yearly, Lunar: true}}
	start := d("2019-05-31")
	for i, r := range rules {
		full, err := Expand(r, start, start, d("2027-12-31"), 0)
		if err != nil {
			t.Fatal(err)
		}
		from, to := d("2024-06-01"), d("2025-06-01")
		var want []time.Time
		for _, x := range full {
			if !x.Before(from) && !x.After(to) {
				want = append(want, x)
			}
		}
		got, _ := Expand(r, start, from, to, 0)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("rule %d: window %d dates, walk %d", i, len(got), len(want))
		}
	}
}
