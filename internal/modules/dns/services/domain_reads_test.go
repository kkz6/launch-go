package services

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kkz6/launch-go/internal/modules/dns/models"
	"github.com/kkz6/launch-go/internal/modules/dns/repositories"
	"github.com/kkz6/launch-go/internal/pkg/repository"
	"github.com/kkz6/launch-go/internal/pkg/service"
	"github.com/kkz6/launch-go/tests/testapp"
)

func domainReadFixture(t *testing.T) (*ServiceRegistry, *gorm.DB, *int) {
	t.Helper()
	db := testapp.Database(t, &models.DomainProvider{}, &models.Domain{}, &models.DNSRecord{})
	for _, p := range []struct{ id, team string }{{"provider", "one"}, {"empty", "one"}, {"private", "two"}} {
		// Empty credentials are never used by these database-only read paths.
		require.NoError(t, db.Table("domain_providers").Create(map[string]any{
			"id": p.id, "team_id": p.team, "user_id": "user", "provider": "cloudflare", "credentials": "",
		}).Error)
	}
	for _, d := range []struct{ id, provider, team string }{{"domain", "provider", "one"}, {"second", "provider", "one"}, {"private-domain", "private", "two"}} {
		domain := &models.Domain{DomainProviderID: d.provider, ProviderID: d.id, Address: d.id + ".example", Label: d.id}
		domain.ID = d.id
		domain.TeamID = d.team
		domain.UserID = "user"
		require.NoError(t, db.Create(domain).Error)
	}
	for _, record := range []models.DNSRecord{
		{DomainID: "domain", ProviderID: "ns", Type: "NS", Name: "@", Value: "ns.example", TTL: 300},
		{DomainID: "domain", ProviderID: "www", Type: "A", Name: "www", Value: "192.0.2.1", TTL: 300},
		{DomainID: "domain", ProviderID: "root", Type: "A", Name: "@", Value: "192.0.2.2", TTL: 300},
	} {
		record.TeamID = "one"
		require.NoError(t, db.Create(&record).Error)
	}
	queries := new(int)
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:count_reads", func(tx *gorm.DB) {
		if !tx.DryRun {
			*queries++
		}
	}))
	deps := &ServiceDeps{ModuleDeps: service.ModuleDeps[*repositories.Registry]{Repos: repositories.NewRegistry(db)}}
	return NewServiceRegistry(deps), db, queries
}

func TestProviderListCountsWithoutLoadingDomains(t *testing.T) {
	services, db, queries := domainReadFixture(t)
	providers, counts, err := repositories.NewDomainProviderRepository(db).FindByTeamWithDomainCount(t.Context(), "one")
	require.NoError(t, err)
	require.Len(t, providers, 2)
	require.Equal(t, map[string]int{"provider": 2, "empty": 0}, counts)
	for _, p := range providers {
		require.Empty(t, p.Domains)
	}
	require.Equal(t, 1, *queries, "provider counts should not load domain rows")
	*queries = 0
	responses, err := services.Provider().ListProviders(t.Context(), "one")
	require.NoError(t, err)
	require.Len(t, responses, 2)
	for _, r := range responses {
		require.Equal(t, counts[r.ID], r.DomainsCount)
	}
	require.Equal(t, 1, *queries)
}

func TestDomainPageUsesAuthorizedPreloadedRecords(t *testing.T) {
	services, _, queries := domainReadFixture(t)
	page, err := services.Domain().GetDomainPage(t.Context(), "domain", "one")
	require.NoError(t, err)
	require.Len(t, page.Records, 3)
	require.Equal(t, page.Domain.Records, page.Records)
	require.Equal(t, []string{"ns.example"}, page.Nameservers)
	require.NotNil(t, page.Provider)
	require.Equal(t, "provider", page.Provider.ID)
	require.Equal(t, "@", page.Records[0].Name)
	require.Equal(t, "www", page.Records[1].Name)
	require.Equal(t, 3, *queries, "domain, provider and records should each be read once")
	*queries = 0
	records, err := services.Domain().GetDomainRecords(t.Context(), "domain", "one")
	require.NoError(t, err)
	require.Equal(t, page.Records, records)
	require.Equal(t, 3, *queries)
	_, err = services.Domain().GetDomainPage(t.Context(), "domain", "two")
	require.True(t, repository.IsNotFound(err))
	_, err = services.Domain().GetDomainRecords(t.Context(), "domain", "two")
	require.True(t, repository.IsNotFound(err))
}
