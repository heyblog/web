//go:build integration

package integration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/features/siteaudit"

	"github.com/google/uuid"
)

func TestSiteCheckResourceCorrection(t *testing.T) {
	f := newCredentialFixture(t)
	ctx := t.Context()
	siteaudit.RegisterSiteChecks(f.router.API, siteaudit.NewRepository(f.pool), f.service, f.redis, nil)
	key := f.create(t, apikey.AudienceInternal)
	if _, err := f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite}}); err != nil {
		t.Fatal(err)
	}
	call := func(path string, input any, want int) map[string]any {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/internal/v1/site-checks/"+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key.Token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s status %d want %d: %s", path, w.Code, want, w.Body)
		}
		out := map[string]any{}
		if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	type originalDecision struct {
		siteaudit.CheckRequest
		Revision string `json:"revision"`
		Key      string `json:"key"`
		Mode     string `json:"mode"`
	}
	for i, tc := range []struct {
		host, external  string
		pathMove, cross bool
	}{
		{"www.gtdstudy.com", "http://yibie.github.io", false, false},
		{"wdxtub.com", "https://www.wdxtub.com", false, true},
		{"blog.imcao.com", "https://www.imcao.cn", false, true},
		{"www.pai.gg", "", true, false},
		{"www.notbigcake.net", "https://bigcake.cakemc.top", false, true},
	} {
		target := insertBlogSite(ctx, t, f.pool, fmt.Sprintf("Res%06d", i), "Resource", tc.host)
		source := target
		if tc.cross {
			source = insertBlogSite(ctx, t, f.pool, fmt.Sprintf("Src%06d", i), "Resource", fmt.Sprintf("source%d.example.test", i))
		}
		var feedID string
		if tc.pathMove {
			err := f.pool.QueryRow(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Feed','RELATIVE','/feed.xml?q=1','/feed.xml?q=1',true) RETURNING id::text`, target).Scan(&feedID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.pool.Exec(ctx, `INSERT INTO blog.site_resources(site_id,kind,location_type,url_ref,url_key) VALUES($1,'SITEMAP','RELATIVE','/sitemap.xml','/sitemap.xml')`, target); err != nil {
				t.Fatal(err)
			}
		} else {
			url := tc.external + "/feed.xml?q=1"
			if err := f.pool.QueryRow(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,external_url,url_key,is_default) VALUES($1,'Feed','EXTERNAL',$2,$2,true) RETURNING id::text`, target, url).Scan(&feedID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_resources(site_id,kind,location_type,external_url,url_key) VALUES($1,'SITEMAP','EXTERNAL',$2,$2)`, target, tc.external+"/sitemap.xml"); err != nil {
				t.Fatal(err)
			}
		}
		for _, sql := range []string{`INSERT INTO operations.feed_documents(feed_id,etag) VALUES($1,'keep')`, `INSERT INTO operations.feed_items(feed_id,item_key,title,url,published) VALUES($1,'one','Title','https://example.test/post','2026-01-01')`} {
			if _, err := f.pool.Exec(ctx, sql, feedID); err != nil {
				t.Fatal(err)
			}
		}
		var before []byte
		if err := f.pool.QueryRow(ctx, `SELECT directory.site_change_state($1)||jsonb_build_object('destination',directory.site_change_state($2))`, source, target).Scan(&before); err != nil {
			t.Fatal(err)
		}
		dest := "https://" + tc.host + "/"
		kind := "SITE_ADDRESS"
		choices := map[string]string(nil)
		if tc.cross {
			kind = "SITE_REDIRECT"
			choices = map[string]string{"feeds": "target", "resources": "target"}
		}
		if tc.pathMove {
			dest += "start.php"
			if _, err := f.pool.Exec(ctx, `UPDATE site_registry.sites SET base_path='/start.php' WHERE id=$1`, target); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE blog.site_feeds SET url_ref='/start.php/feed.xml?q=1',url_key='/start.php/feed.xml?q=1' WHERE id=$1`, feedID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE blog.site_resources SET url_ref='/start.php/sitemap.xml',url_key='/start.php/sitemap.xml' WHERE site_id=$1`, target); err != nil {
				t.Fatal(err)
			}
		}
		original := originalDecision{CheckRequest: siteaudit.CheckRequest{ID: source.String(), Version: "1", Action: "redirect", TargetURL: dest, Choices: choices}, Revision: "old-preview", Key: uuid.NewString(), Mode: "manual"}
		raw, err := json.Marshal([]any{original})
		if err != nil {
			t.Fatal(err)
		}
		stored := map[string]any{"key": original.Key, "targetId": target.String(), "client": key.Client.ID, "digest": fmt.Sprintf("%x", sha256.Sum256(raw))}
		if _, err = f.pool.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,before_state,after_state,batch_id)
 SELECT id,$2,'manual',revision,$3,directory.site_change_state(id)||jsonb_build_object('destination',directory.site_change_state($4),'check',$5::jsonb),$6 FROM site_registry.sites WHERE id=$1`, source, kind, before, target, stored, original.Key); err != nil {
			t.Fatal(err)
		}
		request := map[string]any{"original": original}
		preview := call("resource-calibration-preview", request, 200)
		if preview["status"] != "ready" || len(preview["changes"].([]any)) != 2 {
			t.Fatalf("%s preview: %#v", tc.host, preview)
		}
		for _, v := range preview["changes"].([]any) {
			c := v.(map[string]any)
			want := "https://" + tc.host + "/sitemap.xml"
			if c["kind"] == "FEED" {
				want = "https://" + tc.host + "/feed.xml?q=1"
			}
			if c["afterUrl"] != want {
				t.Fatalf("bad correction: %#v", c)
			}
		}
		bad := original
		bad.TargetURL = "https://arbitrary.example/"
		call("resource-calibration-preview", map[string]any{"original": bad}, 409)
		call("resource-calibration-apply", map[string]any{"original": original, "revision": "stale"}, 409)
		if i == 1 {
			key.Client.Name = "Resource correction owner"
			if _, err = f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite}}); err != nil {
				t.Fatal(err)
			}
			other := f.create(t, apikey.AudienceInternal)
			if _, err = f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: other.Client.ID, Name: other.Client.Name, Enabled: true, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite}}); err != nil {
				t.Fatal(err)
			}
			ownToken := key.Token
			key.Token = other.Token
			call("resource-calibration-preview", request, 409)
			call("resource-calibration-apply", map[string]any{"original": original, "revision": preview["revision"]}, 409)
			key.Token = ownToken
		}
		if i == 0 {
			if _, err = f.pool.Exec(ctx, `UPDATE blog.site_feeds SET external_url='https://manual.example/new',url_key='https://manual.example/new' WHERE id=$1`, feedID); err != nil {
				t.Fatal(err)
			}
			if got := call("resource-calibration-preview", request, 200); got["status"] != "later_changed" {
				t.Fatalf("later edit not protected: %#v", got)
			}
			call("resource-calibration-apply", map[string]any{"original": original, "revision": preview["revision"]}, 409)
			if _, err = f.pool.Exec(ctx, `UPDATE blog.site_feeds SET external_url=$2,url_key=$2 WHERE id=$1`, feedID, tc.external+"/feed.xml?q=1"); err != nil {
				t.Fatal(err)
			}
			// A new resource can collide with the corrected feed, and must block all writes.
			if _, err = f.pool.Exec(ctx, `INSERT INTO blog.site_resources(site_id,kind,location_type,url_ref,url_key) VALUES($1,'LINK_PAGE','RELATIVE','/feed.xml?q=1','/feed.xml?q=1')`, target); err != nil {
				t.Fatal(err)
			}
			if got := call("resource-calibration-preview", request, 200); got["status"] != "address_conflict" {
				t.Fatalf("collision accepted: %#v", got)
			}
			if _, err = f.pool.Exec(ctx, `DELETE FROM blog.site_resources WHERE site_id=$1 AND kind='LINK_PAGE'`, target); err != nil {
				t.Fatal(err)
			}
		}
		preview = call("resource-calibration-preview", request, 200)
		apply := map[string]any{"original": original, "revision": preview["revision"]}
		rec := call("resource-calibration-apply", apply, 200)
		retry := call("resource-calibration-apply", apply, 200)
		if rec["createdAt"] != retry["createdAt"] {
			t.Fatal("retry duplicated correction")
		}
		var retained bool
		if err = f.pool.QueryRow(ctx, `SELECT f.location_type='RELATIVE' AND f.url_ref='/feed.xml?q=1' AND d.etag='keep' AND EXISTS(SELECT FROM operations.feed_items i WHERE i.feed_id=f.id) FROM blog.site_feeds f JOIN operations.feed_documents d ON d.feed_id=f.id WHERE f.id=$1`, feedID).Scan(&retained); err != nil || !retained {
			t.Fatalf("history lost: %v", err)
		}
		if got := call("resource-calibration-preview", request, 200); got["status"] != "applied" {
			t.Fatalf("receipt missing: %#v", got)
		}
		if i == 4 {
			if _, err = f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead}}); err != nil {
				t.Fatal(err)
			}
			call("resource-calibration-apply", apply, 403)
		}
	}
}
