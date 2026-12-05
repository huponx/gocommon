// Package ddlcheck compares the schema.sql files of gocommon with the baselines of the service databases in
// db-migration, so the two cannot drift apart.
package ddlcheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// MigrationsDir is where db-migration lives relative to a package of gocommon (a package one level below the repo root; the repos are siblings).
const MigrationsDir = "../../db-migration/migrations"

var (
	lineComment = regexp.MustCompile(`--[^\n]*`)
	spaces      = regexp.MustCompile(`\s+`)
)

// Normalize drops comments and collapses white space.
func Normalize(sql string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(lineComment.ReplaceAllString(sql, ""), " "))
}

// RequireInBaseline fails the test unless the baseline of every named service database
// (db-migration/migrations/<service>/V1__baseline.sql, a pg_dump) has the table of schema with every column of it and
// every index of it. Types and constraints are not compared: pg_dump spells them differently (bigserial, timestamptz).
// It skips when db-migration is not next to this repo.
func RequireInBaseline(t *testing.T, schema string, services ...string) {
	t.Helper()
	tableRe := regexp.MustCompile(`(?is)CREATE TABLE (\w+)\s*\((.*?)\);`)
	indexRe := regexp.MustCompile(`(?i)CREATE (?:UNIQUE )?INDEX (\w+) ON (\w+)`)
	clean := lineComment.ReplaceAllString(schema, "")
	for _, svc := range services {
		path := filepath.Join(MigrationsDir, svc, "V1__baseline.sql")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("db-migration baseline of %s not found next to gocommon", svc)
		}
		base := string(raw)
		for _, m := range tableRe.FindAllStringSubmatch(clean, -1) {
			table := m[1]
			block := regexp.MustCompile(`(?is)CREATE TABLE public\.` + table + ` \((.*?)\n\);`).FindStringSubmatch(base)
			if block == nil {
				t.Errorf("%s: table %s of schema.sql is not in the baseline", svc, table)
				continue
			}
			for _, def := range topLevelParts(m[2]) {
				fields := strings.Fields(def)
				if len(fields) == 0 || strings.EqualFold(fields[0], "PRIMARY") || strings.EqualFold(fields[0], "CONSTRAINT") {
					continue
				}
				if !regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(fields[0]) + ` `).MatchString(block[1]) {
					t.Errorf("%s: column %s.%s of schema.sql is not in the baseline", svc, table, fields[0])
				}
			}
		}
		for _, m := range indexRe.FindAllStringSubmatch(clean, -1) {
			if !strings.Contains(base, "CREATE INDEX "+m[1]+" ON public."+m[2]) && !strings.Contains(base, "CREATE UNIQUE INDEX "+m[1]+" ON public."+m[2]) {
				t.Errorf("%s: index %s of schema.sql is not in the baseline", svc, m[1])
			}
		}
	}
}

// topLevelParts splits a column list at the commas outside parentheses.
func topLevelParts(body string) []string {
	var parts []string
	depth, start := 0, 0
	for i, r := range body {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, body[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, body[start:])
}
