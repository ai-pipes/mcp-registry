//go:build integration

package pgtest

import (
	"context"
	"net/url"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// poolerImage is PgBouncer 1.25.2, pinned by the digest of its multi-arch index.
const poolerImage = "edoburu/pgbouncer:v1.25.2-p0@sha256:7d7a27d9e90985cab5cf42256f5c13a3120baa4b055b69df37beb272b89b2340"

// StartPooler puts PgBouncer in transaction mode in front of the shared Postgres and returns
// databaseURL (one of StartURL) through it: a transaction may run on another server connection than
// the one before it, so nothing kept in the session survives. Prepared statements are off there, so
// the address carries prepare=false, as an operator writes it.
func StartPooler(t *testing.T, databaseURL string) string {
	t.Helper()
	server(t)
	ctx := context.Background()
	host, err := container.ContainerIP(ctx)
	if err != nil {
		t.Fatalf("pgtest: address of Postgres: %v", err)
	}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: poolerImage,
			Env: map[string]string{
				"DB_HOST": host, "DB_PORT": "5432", "DB_USER": adminUser, "DB_PASSWORD": adminPassword, "DB_NAME": "*",
				"AUTH_TYPE": "scram-sha-256", "POOL_MODE": "transaction", "MAX_PREPARED_STATEMENTS": "0",
			},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor:   wait.ForListeningPort("5432/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("pgtest: cannot start PgBouncer: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(context.Background()) })
	endpoint, err := c.PortEndpoint(ctx, "5432/tcp", "")
	if err != nil {
		t.Fatalf("pgtest: address of PgBouncer: %v", err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Host = endpoint
	q := u.Query()
	q.Set("prepare", "false")
	u.RawQuery = q.Encode()
	return u.String()
}
