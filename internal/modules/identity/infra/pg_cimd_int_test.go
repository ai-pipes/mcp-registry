//go:build integration

package infra

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const metadataURL = "https://app.example.com/oauth/client.json"

func metadataReg(t *testing.T, name string, redirects ...string) domain.ClientRegistration {
	t.Helper()
	return domain.ClientRegistration{Name: name, RedirectURIs: redirects, ApplicationType: "native"}
}

func TestUpsertMetadataClientInsertsThenUpdates(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	if c := must(f.a.OAuth.FindClientByMetadataURL(ctx, metadataURL)); c != nil {
		t.Fatalf("found %+v before any fetch", c)
	}
	first := must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "First", "https://app.example.com/cb"), t0, time.Hour))
	if !isUUID(first.ID) || first.MetadataURL != metadataURL || first.Name != "First" || !first.MetadataFetchedAt.Equal(t0) ||
		first.MetadataMaxAge != time.Hour || first.ApplicationType != "native" || first.ClientURI != "" {
		t.Fatalf("inserted %+v", first)
	}
	later := t0.Add(2 * time.Hour)
	reg := metadataReg(t, "Second", "http://localhost:1/cb")
	reg.ClientURI = "https://app.example.com"
	second := must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, reg, later, 5*time.Minute))
	if second.ID != first.ID || second.Name != "Second" || second.RedirectURIs[0] != "http://localhost:1/cb" ||
		!second.MetadataFetchedAt.Equal(later) || second.MetadataMaxAge != 5*time.Minute || second.ClientURI != "https://app.example.com" {
		t.Fatalf("updated %+v", second)
	}
	byURL := must(f.a.OAuth.FindClientByMetadataURL(ctx, metadataURL))
	byID := must(f.a.OAuth.FindClient(ctx, first.ID))
	if byURL == nil || byID == nil || byURL.ID != first.ID || byID.MetadataURL != metadataURL {
		t.Fatalf("by URL %+v, by id %+v", byURL, byID)
	}
	// A registered client reads as before: no URL, no fetch time.
	dcr := must(f.a.OAuth.FindClient(ctx, f.client))
	if dcr.MetadataURL != "" || !dcr.MetadataFetchedAt.IsZero() || dcr.MetadataMaxAge != 0 {
		t.Fatalf("registered client %+v", dcr)
	}
}

func TestTwoUpsertsOfOneURLKeepOneRow(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "X", "https://app.example.com/cb"), t0, time.Hour)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = c.ID
		}()
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("ids %v", ids)
		}
	}
	if n := f.count(t, `select count(*) from identity.oauth_clients where metadata_url = $1`, metadataURL); n != 1 {
		t.Fatalf("%d rows", n)
	}
}

// Two replicas fetch one document at once and the older fetch writes last: the newer document stays,
// and the older writer gets the stored (newer) row back.
func TestAnOlderFetchNeverOverwritesANewerOne(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	newer := t0.Add(time.Minute)
	must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "Newer", "https://app.example.com/new"), newer, 5*time.Minute))
	got := must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "Older", "https://app.example.com/old"), t0, time.Hour))
	if got == nil || got.Name != "Newer" || got.RedirectURIs[0] != "https://app.example.com/new" ||
		!got.MetadataFetchedAt.Equal(newer) || got.MetadataMaxAge != 5*time.Minute {
		t.Fatalf("the older write returned %+v", got)
	}
	stored := must(f.a.OAuth.FindClientByMetadataURL(ctx, metadataURL))
	if stored.Name != "Newer" || !stored.MetadataFetchedAt.Equal(newer) {
		t.Fatalf("stored %+v", stored)
	}
	// The same fetch time again (a repeat of one answer) still writes.
	again := must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "Same", "https://app.example.com/new"), newer, 5*time.Minute))
	if again.Name != "Same" {
		t.Fatalf("an equal fetch time was dropped: %+v", again)
	}

	// Many writers at once, each with its own fetch time: the newest one is what stays.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := newer.Add(time.Duration(i+1) * time.Second)
			if _, err := f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, fmt.Sprintf("W%d", i), "https://app.example.com/cb"), at, time.Hour); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	final := must(f.a.OAuth.FindClientByMetadataURL(ctx, metadataURL))
	if final.Name != "W7" || !final.MetadataFetchedAt.Equal(newer.Add(8*time.Second)) {
		t.Fatalf("after concurrent writers: %+v", final)
	}
}

func TestPruneRemovesANeverGrantedMetadataClient(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	c := must(f.a.OAuth.UpsertMetadataClient(ctx, metadataURL, metadataReg(t, "X", "https://app.example.com/cb"), t0, time.Hour))
	sqlExec(t, f.pool, `update identity.oauth_clients set created_at = now() - interval '25 hours' where id = $1`, c.ID)
	if err := f.a.OAuth.Prune(ctx, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	if must(f.a.OAuth.FindClientByMetadataURL(ctx, metadataURL)) != nil {
		t.Fatal("a never granted metadata client outlived UnusedClientTTL")
	}
}
