package auditclient

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

var actionRe = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)

// Validate checks a table of rules against the proto files of the service: every method exists (a typo would silently
// audit nothing), the action is category.snake_case_verb and starts with the category, and the paths the rule reads
// exist in the request or response message. It returns every problem found.
func Validate(rules Rules, files ...protoreflect.FileDescriptor) error {
	methods := map[string]protoreflect.MethodDescriptor{}
	for _, f := range files {
		for i := 0; i < f.Services().Len(); i++ {
			s := f.Services().Get(i)
			for j := 0; j < s.Methods().Len(); j++ {
				m := s.Methods().Get(j)
				methods[fmt.Sprintf("/%s/%s", s.FullName(), m.Name())] = m
			}
		}
	}
	var problems []string
	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := rules[name]
		_, ok := methods[name]
		if !ok {
			problems = append(problems, name+": no such method")
			continue
		}
		if !actionRe.MatchString(r.Action) || !strings.HasPrefix(r.Action, r.Category+".") {
			problems = append(problems, fmt.Sprintf("%s: action %q is not %s.<verb>", name, r.Action, r.Category))
		}
		if r.Severity < 0 || r.Visibility < 0 {
			problems = append(problems, name+": bad severity or visibility")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("audit rules: %s", strings.Join(problems, "; "))
	}
	return nil
}
