package alerts

import (
	"testing"

	"github.com/oneaccord/restro/api/internal/dbtest"

	"go.uber.org/zap"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// Every audit row queues an audit.created poke (id = audit id), rule or not.
func TestAuditRowQueuesAuditCreated(t *testing.T) {
	ctx, take := WithEvents(dbtest.Ctx())
	(&engine{log: zap.NewNop()}).onAudit(ctx, nil, sqlc.AuditLog{ID: 42, Action: "logout"})
	evs := take()
	if len(evs) != 1 || evs[0].Type != EventAuditCreated || evs[0].ID != "42" {
		t.Fatalf("events = %+v", evs)
	}
}
