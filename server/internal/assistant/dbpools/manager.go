// Package dbpools configures PostgreSQL connection pools for a manager process, and reports on them (HealthDeep).
//
//persona:layer application
package dbpools

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
)

// The manager's connection bulkheads (#18578): requests, its own loops and the control plane each get a pool of
// their own, so a loop or a stuck transaction that exhausts one cannot starve the others.
type managerLimits struct {
	foreground int32
	background int32
	control    int32
	lease      int32
}

// LoadManagerLimits reads and validates the environment overrides for the manager pools.
func LoadManagerLimits() (managerLimits, error) {
	limits := managerLimits{foreground: 12, background: 6, control: 2, lease: 1}
	for _, setting := range []struct {
		name  string
		limit *int32
	}{
		{"PERSONA_MANAGER_DB_FOREGROUND_CONNS", &limits.foreground},
		{"PERSONA_MANAGER_DB_BACKGROUND_CONNS", &limits.background},
		{"PERSONA_MANAGER_DB_CONTROL_CONNS", &limits.control},
		{"PERSONA_MANAGER_DB_LEASE_CONNS", &limits.lease},
	} {
		value := strings.TrimSpace(identity.Getenv(setting.name))
		if value == "" {
			continue
		}
		size, err := strconv.ParseInt(value, 10, 32)
		if err != nil || size < 1 {
			return managerLimits{}, fmt.Errorf("%s must be a positive integer", setting.name)
		}
		*setting.limit = int32(size)
	}
	return limits, nil
}

// Options configures the manager connection pools.
func (limits managerLimits) Options(logf func(string, ...any)) []db.OpenOption {
	return []db.OpenOption{
		db.WithPoolRole(db.PoolForeground), db.WithMaxConns(limits.foreground),
		db.WithRolePool(db.PoolBackground, limits.background), db.WithRolePool(db.PoolControl, limits.control),
		db.WithRolePool(db.PoolLease, limits.lease),
		db.WithLogf(logf),
	}
}

// CheckCapacity warns at start when the server's max_connections leaves no room for this manager's pools and a
// second one overlapping a restart. Best effort: a role that may not read the setting gets a line, never a failure.
func (limits managerLimits) CheckCapacity(ctx context.Context, d *db.DB, logf func(string, ...any)) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := d.CheckPoolCapacity(ctx)
	if err != nil {
		wanted := int64(limits.foreground) + int64(limits.background) + int64(limits.control) + int64(limits.lease)
		logf("database: could not check max_connections for the %d connections of the pools (continuing): %v", wanted, err)
		return
	}
	if room := c.Headroom(); room < c.Wanted {
		logf("database: max_connections=%d (reserved %d, %d open elsewhere) leaves room for %d more beyond this manager's %d pooled connections: "+
			"a second manager overlapping a restart (another %d) may be refused; raise max_connections", c.MaxConnections, c.Reserved,
			c.InUse-c.Ours, room, c.Wanted, c.Wanted)
	}
}
