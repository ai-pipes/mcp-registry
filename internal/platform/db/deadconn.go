package db

import (
	"net"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A database server lost without closing its connections (its node is off, the network is cut) says
// nothing: Linux would wait about 15 minutes for the answer to a statement, and pgxpool sets no
// limit of its own. After a failover the pool would stay full of such connections, though the new
// primary answers. None of the limits below is one on a statement: a long one keeps running as
// long as the server's kernel answers.
const (
	// deadAfter is how long sent data may stay unconfirmed before the connection is given up.
	deadAfter = 15 * time.Second
	// probeEvery and probeCount are the probes of a connection that waits for an answer.
	probeEvery = 5 * time.Second
	probeCount = 3
	// pingBound limits the pool's check of a connection that was idle for a second or more.
	pingBound = 3 * time.Second
	// defaultConnectTimeout limits a new connection, sign-in included, when the address has no
	// connect_timeout. It applies to each host of a list.
	defaultConnectTimeout = 10 * time.Second
)

// leaveDeadConnections makes the pool give up connections whose server no longer answers.
func leaveDeadConnections(cfg *pgxpool.Config) {
	if cfg.ConnConfig.ConnectTimeout <= 0 {
		cfg.ConnConfig.ConnectTimeout = defaultConnectTimeout
	}
	cfg.PingTimeout = pingBound
	cfg.ConnConfig.DialFunc = dialer(cfg.ConnConfig.ConnectTimeout).DialContext
}

func dialer(connectTimeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:         connectTimeout,
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: probeEvery, Interval: probeEvery, Count: probeCount},
		Control: func(network, _ string, c syscall.RawConn) error {
			if network != "unix" {
				// Best effort: without the option the probes alone find a dead idle connection.
				_ = setUserTimeout(c, deadAfter)
			}
			return nil
		},
	}
}
