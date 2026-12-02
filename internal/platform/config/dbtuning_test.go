package config_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestLoadDatabaseTuning(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.DBPoolMax != 10 || c.DBStatementTimeoutMS != 30000 {
		t.Fatalf("defaults: %d, %v", c.DBPoolMax, c.DBStatementTimeoutMS)
	}
	c, err = config.Load(baseEnv(t).with("DB_POOL_MAX", "200", "DB_STATEMENT_TIMEOUT_MS", "0"), noFiles)
	if err != nil || c.DBPoolMax != 200 || c.DBStatementTimeoutMS != 0 {
		t.Fatalf("%v: %d, %v", err, c.DBPoolMax, c.DBStatementTimeoutMS)
	}
	c, err = config.Load(baseEnv(t).with("DB_POOL_MAX", "2", "DB_STATEMENT_TIMEOUT_MS", "3600000"), noFiles)
	if err != nil || c.DBPoolMax != 2 || c.DBStatementTimeoutMS != 3600000 {
		t.Fatalf("%v: %d, %v", err, c.DBPoolMax, c.DBStatementTimeoutMS)
	}
	c, err = config.Load(baseEnv(t).with("DB_POOL_MAX", "", "DB_STATEMENT_TIMEOUT_MS", ""), noFiles)
	if err != nil || c.DBPoolMax != 10 || c.DBStatementTimeoutMS != 30000 {
		t.Fatalf("empty means unset: %v: %d, %v", err, c.DBPoolMax, c.DBStatementTimeoutMS)
	}
}

func TestLoadRefusesBadDatabaseTuning(t *testing.T) {
	bad := map[string][]string{
		"DB_POOL_MAX":             {"1", "201", "0", "ten", "-5", "2.5"},
		"DB_STATEMENT_TIMEOUT_MS": {"-1", "3600001", "soon"},
	}
	for name, values := range bad {
		for _, v := range values {
			_, err := config.Load(baseEnv(t).with(name, v), noFiles)
			if err == nil || !strings.Contains(err.Error(), "  "+name+": ") {
				t.Errorf("%s=%s: %v", name, v, err)
			}
		}
	}
}
