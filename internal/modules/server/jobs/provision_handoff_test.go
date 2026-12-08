package jobs

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/kkz6/launch-go/internal/config"
	"github.com/kkz6/launch-go/internal/database/serializers"
	"github.com/kkz6/launch-go/internal/modules/server/models"
	"github.com/kkz6/launch-go/internal/modules/server/repositories"
	"github.com/kkz6/launch-go/internal/modules/server/types"
	"github.com/kkz6/launch-go/internal/pkg/queue"
	"github.com/kkz6/launch-go/internal/pkg/taskrunner"
	"github.com/kkz6/launch-go/tests/testutil"
)

func TestWaitForSSHRecoversFromArchivedProvisionHandoff(t *testing.T) {
	ctx := t.Context()
	require.NoError(t, serializers.SetEncryptionKey([]byte("0123456789abcdef0123456789abcdef")))
	db := testutil.SQLite(t, &models.Server{}, &models.InstalledService{})
	ip, provider := "192.0.2.10", "provider"
	server := models.Server{Name: "retry", Status: types.ServerStatusStarting, PublicIPv4: &ip,
		PrivateKey: "key", Provider: types.ProviderDigitalOcean, ServerProviderID: &provider}
	server.TeamID = "team"
	require.NoError(t, db.Create(&server).Error)
	logger := zerolog.Nop()
	client := queue.NewClient(config.RedisConfig{Address: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	dispatcher := taskrunner.NewFakeDispatcher()
	deps := NewJobDepsWithParams(db, repositories.NewRegistry(db), &logger, nil, dispatcher, nil, client)
	wait := WaitForServerToConnectJob{Deps: deps, Payload: WaitForServerToConnectPayload{
		ServerID: server.ID, TeamID: server.TeamID, ServerProviderID: provider,
	}}
	oldTask, err := NewProvisionServerTask(server.ID, server.TeamID, nil, nil)
	require.NoError(t, err)
	info, err := client.EnqueueDefault(oldTask)
	require.NoError(t, err)
	require.NoError(t, client.Inspector().ArchiveTask(info.Queue, info.ID))
	err = wait.Handle(ctx)
	require.ErrorContains(t, err, "archived")
	wait.Failed(ctx, err)
	require.NoError(t, db.First(&server, "id = ?", server.ID).Error)
	require.Equal(t, types.ServerStatusFailed, server.Status)
	require.True(t, server.Connected)
	pending, err := client.Inspector().ListPendingTasks(queue.QueueDefault)
	require.NoError(t, err)
	require.Empty(t, pending, "a failed enqueue must preserve the live host")

	require.NoError(t, db.Model(&server).Updates(map[string]any{"status": types.ServerStatusStarting, "provision_attempt": 1}).Error)
	require.NoError(t, wait.Handle(ctx))
	wait.Failed(ctx, errors.New("late failure"))
	require.Equal(t, 1, dispatcher.ExecutionCount())
	wait.Payload.Attempt = 1
	require.NoError(t, wait.Handle(ctx))
	require.NoError(t, wait.Handle(ctx))
	pending, err = client.Inspector().ListPendingTasks(queue.QueueDefault)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, TypeProvisionServer, pending[0].Type)
	var next ProvisionServerPayload
	require.NoError(t, json.Unmarshal(pending[0].Payload, &next))
	require.Equal(t, int64(1), next.Attempt)

	stale := ProvisionServerJob{Deps: deps, Payload: ProvisionServerPayload{ServerID: server.ID, TeamID: server.TeamID}}
	require.NoError(t, stale.Handle(ctx))
	stale.Failed(ctx, errors.New("stale delivery"))
	active := ProvisionServerJob{Deps: deps, Payload: next}
	require.NoError(t, active.claim(ctx))
	require.NotNil(t, active.server)
	duplicate := ProvisionServerJob{Deps: deps, Payload: next}
	require.NoError(t, duplicate.Handle(ctx))
	wait.Failed(ctx, errors.New("lost enqueue acknowledgement"))
	require.NoError(t, db.First(&server, "id = ?", server.ID).Error)
	require.Equal(t, types.ServerStatusProvisioning, server.Status)
	require.True(t, server.Connected)
}
