// Fixture: an enterprise module reads its own schema, the edition's platform schema and the
// platform's tables.
package infra

const (
	q1 = "select id from ee_demo.things join ee_platform.restrictions on true"
	q2 = "insert into platform.outbox (type) values ('ee_demo.thing_added')"
)
