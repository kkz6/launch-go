package services

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kkz6/launch-go/internal/modules/server/dto"
	"github.com/kkz6/launch-go/internal/modules/server/jobs"
	"github.com/kkz6/launch-go/internal/modules/server/models"
	servertemplates "github.com/kkz6/launch-go/internal/modules/server/tasks/templates"
	"github.com/kkz6/launch-go/internal/modules/server/types"
	"github.com/kkz6/launch-go/internal/pkg/queue"
	"github.com/kkz6/launch-go/internal/pkg/taskrunner"
	"github.com/kkz6/launch-go/internal/pkg/taskrunner/markers"
	"github.com/kkz6/launch-go/internal/pkg/taskrunner/templates"
)

func TestProvisionSoftwareFromSavedSelection(t *testing.T) {
	for _, tc := range []struct {
		name           string
		engine         string
		legacySoftware string
		want           []string
	}{
		{name: "empty database profile", engine: "none"},
		{name: "selected database", engine: "postgresql16", want: []string{"postgresql16"}},
		{name: "legacy defaults", want: []string{"supervisor", "caddy2", "php83", "composer2", "mysql80"}},
		{name: "legacy selection", legacySoftware: "postgresql16", want: []string{"postgresql16"}},
		{name: "legacy unrecognized selection", legacySoftware: "retired-software"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, teamID := initialProvisionFixture(t)
			db := svc.DB()
			var serverID string
			if tc.engine != "" {
				account := &models.ServerProvider{Provider: types.ProviderLinode, TeamID: &teamID, Connected: true, Credentials: `{"token":"fixture"}`}
				require.NoError(t, db.Create(account).Error)
				installAgent := false
				created, err := svc.CreateServer(t.Context(), teamID, "owner", &dto.CreateServerRequest{
					Name: "Database host", Type: "database", Provider: types.ProviderLinode.String(), Size: "g6-nanode-1", Region: "us-east",
					CredentialID: account.ID, DatabaseType: tc.engine, InstallAgent: &installAgent,
				})
				require.NoError(t, err)
				serverID = created.ID
			} else {
				server := models.Server{Name: "Legacy host"}
				server.TeamID = teamID
				require.NoError(t, db.Create(&server).Error)
				serverID = server.ID
				if tc.legacySoftware != "" {
					component := models.InstalledService{Software: tc.legacySoftware}
					component.ServerID = serverID
					require.NoError(t, db.Create(&component).Error)
				}
			}

			require.NoError(t, db.Model(&models.Server{}).Where("id = ?", serverID).Update("status", types.ServerStatusStarting).Error)
			requireProvisionSoftware(t, svc, jobs.ProvisionServerPayload{ServerID: serverID, TeamID: teamID}, tc.want)
		})
	}
}

func TestRetryProvisionKeepsEmptySoftwareSelection(t *testing.T) {
	svc, _, teamID := initialProvisionFixture(t)
	installAgent := false
	server, err := svc.CreateServer(t.Context(), teamID, "owner", &dto.CreateServerRequest{
		Name: "Custom host", Type: "database", Provider: types.ProviderCustom.String(), IP: "192.0.2.10",
		DatabaseType: "none", InstallAgent: &installAgent,
	})
	require.NoError(t, err)
	require.NoError(t, svc.DB().Model(&models.Server{}).Where("id = ?", server.ID).
		Updates(map[string]any{"status": types.ServerStatusFailed, "public_ipv4": nil}).Error)
	require.NoError(t, svc.RetryProvision(t.Context(), server.ID, teamID, "owner"))

	pending, err := svc.Queue.Inspector().ListPendingTasks(queue.QueueDefault)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, jobs.TypeProvisionServer, pending[0].Type)
	var payload jobs.ProvisionServerPayload
	require.NoError(t, json.Unmarshal(pending[0].Payload, &payload))
	require.Equal(t, server.ID, payload.ServerID)
	require.Positive(t, payload.Attempt)
	requireProvisionSoftware(t, svc, payload, nil)
}

func requireProvisionSoftware(t *testing.T, svc *Service, payload jobs.ProvisionServerPayload, want []string) {
	t.Helper()
	db := svc.DB()
	require.NoError(t, db.AutoMigrate(&models.Task{}))
	if !templates.Has("server", "provision/configure_firewall.sh") {
		require.NoError(t, templates.Register("server", servertemplates.FS, nil))
	}
	job := jobs.ProvisionServerJob{
		Deps:    jobs.NewJobDepsWithParams(db, svc.Repos(), svc.Logger, nil, &taskrunner.Dispatcher{}, nil, svc.Queue),
		Payload: payload,
	}
	require.ErrorContains(t, job.Handle(t.Context()), "no public IP")
	var task models.Task
	require.NoError(t, db.Where("server_id = ?", payload.ServerID).First(&task).Error)
	script := task.Script.String()
	require.Contains(t, script, markers.BashEchoStepCompleted(types.ProvisionStepDetectOS.String()))
	var installed []string
	for line := range strings.SplitSeq(script, "\n") {
		marker := markers.Parse(strings.TrimSuffix(strings.TrimPrefix(line, `echo "`), `"`))
		if marker != nil && marker.Type == markers.SoftwareInstalled {
			installed = append(installed, marker.Value)
		}
	}
	require.Equal(t, want, installed)
}

func TestProvisionDoesNotStartWhenSoftwareCannotBeRead(t *testing.T) {
	svc, _, teamID := initialProvisionFixture(t)
	db := svc.DB()
	require.NoError(t, db.AutoMigrate(&models.Task{}))
	server := models.Server{Name: "Unreadable profile", Status: types.ServerStatusStarting}
	server.TeamID = teamID
	require.NoError(t, db.Create(&server).Error)
	require.NoError(t, db.Migrator().DropTable(&models.InstalledService{}))

	job := jobs.ProvisionServerJob{
		Deps:    jobs.NewJobDepsWithParams(db, svc.Repos(), svc.Logger, nil, &taskrunner.Dispatcher{}, nil, svc.Queue),
		Payload: jobs.ProvisionServerPayload{ServerID: server.ID, TeamID: teamID},
	}
	require.ErrorContains(t, job.Handle(t.Context()), "no such table: services")
	var count int64
	require.NoError(t, db.Model(&models.Task{}).Where("server_id = ?", server.ID).Count(&count).Error)
	require.Zero(t, count)
}
