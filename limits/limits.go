// Package limits resolves a numeric limit that an admin sets for everybody and may override for one user: the
// effective value is the override, else the global value, else the default the service ships with.
package limits

import "fmt"

// Effective returns override if set, else global if set, else def.
func Effective(override, global *int, def int) int {
	if override != nil {
		return *override
	}
	if global != nil {
		return *global
	}
	return def
}

// Source says which of the three Effective chose: "user", "global" or "default".
func Source(override, global *int) string {
	switch {
	case override != nil:
		return "user"
	case global != nil:
		return "global"
	}
	return "default"
}

// Check reports an error when v is outside [min, max]; name is the label used in the message.
func Check(name string, v, min, max int) error {
	if v < min || v > max {
		return fmt.Errorf("%s must be between %d and %d", name, min, max)
	}
	return nil
}
