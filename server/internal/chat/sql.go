package chat

import (
	"database/sql"

	"p2pcalls/server/internal/db"
)

// jsonIDRows exposes the value and position of each ID in a bound JSON array.
// The parameter is a SQL placeholder supplied by the caller.
func jsonIDRows(database *sql.DB, parameter string) string {
	if db.IsPostgres(database) {
		return "(SELECT value, ordinality AS key FROM jsonb_array_elements_text(CAST(" + parameter + " AS jsonb)) WITH ORDINALITY)"
	}
	return "json_each(" + parameter + ")"
}
