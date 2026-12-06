// Fixture: an enterprise module reads a core module's table and another enterprise module's.
package infra

const (
	q1 = "select id from identity.users"
	q2 = "select id from ee_other.things"
)
