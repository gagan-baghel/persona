package healthtell

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Tell Health's test hooks (#7891): what only the root's tests take of it, because those tests still run the delivery
// through the whole Service (the fake hub's sends and starts, the cards' ledger, the strength report's run). Each goes
// when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code keeps its unexported names; a hook production code could name by accident can
// never be deleted.

// TellStore is the store the delivery keeps the sentences in.
type TellStore = healthTellStore

// TrainingChatPointer is the training chat's pointer as the store keeps it, under TrainingChatSetting.
type TrainingChatPointer = healthTrainingChat

// TrainingChatSetting is the setting that keeps the training chat's pointer; TellRetryInterval is how long a
// sentence's failed attempts are at least apart.
const (
	TrainingChatSetting = trainingChatKey
	TellRetryInterval   = healthTellRetryInterval
)

// TellRound is one round of the delivery loop on st; true when a whole batch was delivered and more may wait.
func (c *Component) TellRound(ctx context.Context, st TellStore) bool {
	return c.healthTellRound(ctx, st)
}

// TellDelivered records r as delivered into ref on st, as the delivery does once a send or a start went through.
func (c *Component) TellDelivered(ctx context.Context, st TellStore, r db.HealthTell, ref assistantwire.SessionRef) (advance, newFailure bool) {
	return c.healthTellDelivered(ctx, st, r, ref)
}
