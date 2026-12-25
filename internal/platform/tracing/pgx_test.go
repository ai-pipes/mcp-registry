package tracing

import "testing"

func TestStatementName(t *testing.T) {
	for sql, want := range map[string]string{
		"SELECT t.id FROM catalog.tools t JOIN catalog.servers s ON s.id = t.server_id": "SELECT catalog.tools",
		"insert into gateway.calls (id) values ($1)":                                    "INSERT gateway.calls",
		"\n\t  Update identity.users set name = $1":                                     "UPDATE identity.users",
		"delete from ee_platform.restrictions":                                          "DELETE ee_platform.restrictions",
		"WITH x AS (SELECT 1 FROM search.documents) SELECT * FROM x":                    "WITH search.documents",
		"begin":                              "BEGIN",
		"begin isolation level serializable": "BEGIN",
		"commit":                             "COMMIT",
		"rollback":                           "ROLLBACK",
		"set local statement_timeout = 0":    "SET",
		"select 1":                           "SELECT",
		"select(1)":                          "SELECT",
		"select * from public.secrets":       "SELECT",
		`select * from "catalog"."tools"`:    "SELECT",
		"select 'mycatalog.tools'":           "SELECT",
		"":                                   "SQL",
		"   ":                                "SQL",
		"-- a comment\nselect 1":             "SQL",
		"vacuum catalog.tools":               "SQL",
		"hunter2":                            "SQL",
	} {
		if got := statementName(sql); got != want {
			t.Errorf("statementName(%q) = %q, want %q", sql, got, want)
		}
	}
}
