package jobs

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/kkz6/launch-go/internal/modules/server/models"
	"github.com/kkz6/launch-go/internal/modules/server/types"
	"github.com/kkz6/launch-go/tests/testutil"
)

func TestProvisionRunnerOnlyClaimsItsOwnStartingAttempt(t *testing.T) {
	db := testutil.SQLite(t, &models.Server{}, &models.InstalledService{})
	logger := zerolog.Nop()
	server := models.Server{Name: "web", Status: types.ServerStatusStarting, ProvisionAttempt: 2}
	server.TeamID = "team"
	require.NoError(t, db.Create(&server).Error)
	job := ProvisionServerJob{Deps: NewJobDepsWithParams(db, nil, &logger, nil, nil, nil, nil), Payload: ProvisionServerPayload{ServerID: server.ID, TeamID: server.TeamID, Attempt: 1}}
	require.NoError(t, job.Handle(t.Context()))
	job.Failed(t.Context(), errors.New("late failure"))
	job.Payload.Attempt = 2
	job.Payload.TeamID = "other-team"
	require.NoError(t, job.Handle(t.Context()))
	job.Payload.TeamID = server.TeamID

	require.NoError(t, job.claim(t.Context()))
	require.NotNil(t, job.server)
	redelivery := ProvisionServerJob{Deps: job.Deps, Payload: job.Payload}
	require.NoError(t, redelivery.Handle(t.Context()))
	redelivery.Failed(t.Context(), errors.New("duplicate delivery"))
	require.NoError(t, db.First(&server, "id = ?", server.ID).Error)
	require.Equal(t, types.ServerStatusProvisioning, server.Status)
	job.Failed(t.Context(), errors.New("setup failed"))
	require.NoError(t, db.First(&server, "id = ?", server.ID).Error)
	require.Equal(t, types.ServerStatusFailed, server.Status)
}

func TestProvisionRunnerHandlesClaimStorageFailure(t *testing.T) {
	db := testutil.SQLite(t, &models.Server{}, &models.InstalledService{})
	logger := zerolog.Nop()
	server := models.Server{Name: "web", Status: types.ServerStatusStarting}
	server.TeamID = "team"
	require.NoError(t, db.Create(&server).Error)
	job := ProvisionServerJob{Deps: NewJobDepsWithParams(db, nil, &logger, nil, nil, nil, nil), Payload: ProvisionServerPayload{ServerID: server.ID, TeamID: server.TeamID}}
	require.NoError(t, db.Exec("CREATE TRIGGER reject_provision_claim BEFORE UPDATE OF status ON servers BEGIN SELECT RAISE(ABORT, 'write failed'); END").Error)
	require.ErrorContains(t, job.Handle(t.Context()), "write failed")
	job.Failed(t.Context(), errors.New("claim failed"))
	require.NoError(t, db.First(&server, "id = ?", server.ID).Error)
	require.Equal(t, types.ServerStatusStarting, server.Status)
	require.NoError(t, db.Migrator().DropTable(&models.Server{}))
	require.Error(t, job.Handle(t.Context()))
}
