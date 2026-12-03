package limits

import "testing"

func TestEffective(t *testing.T) {
	one, two := 1, 2
	cases := []struct {
		name             string
		override, global *int
		want             int
		src              string
	}{
		{"override wins", &one, &two, 1, "user"},
		{"global next", nil, &two, 2, "global"},
		{"default last", nil, nil, 10, "default"},
		{"override without global", &one, nil, 1, "user"},
	}
	for _, c := range cases {
		if got := Effective(c.override, c.global, 10); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
		if got := Source(c.override, c.global); got != c.src {
			t.Errorf("%s: source %s want %s", c.name, got, c.src)
		}
	}
}

func TestCheck(t *testing.T) {
	if Check("max", 1, 1, 100) != nil || Check("max", 100, 1, 100) != nil {
		t.Fatal("bounds are inclusive")
	}
	if Check("max", 0, 1, 100) == nil || Check("max", 101, 1, 100) == nil {
		t.Fatal("outside the range must fail")
	}
}
