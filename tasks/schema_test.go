package tasks

import (
	"testing"

	"github.com/huponx/gocommon/internal/ddlcheck"
)

func TestSchemaMatchesBaseline(t *testing.T) {
	ddlcheck.RequireInBaseline(t, Schema, "dictionary", "audit")
}
