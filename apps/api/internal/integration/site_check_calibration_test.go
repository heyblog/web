//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/features/siteaudit"

	"github.com/google/uuid"
)

func TestSiteCheckHistoricalClassificationCalibration(t *testing.T) {
	f := newCredentialFixture(t)
	ctx := t.Context()
	siteaudit.RegisterSiteChecks(f.router.API, siteaudit.NewRepository(f.pool), f.service, f.redis, nil)
	key := f.create(t, apikey.AudienceInternal)
	if _, err := f.service.UpdateClient(ctx, apikey.UpdateClientRecord{
		ID: key.Client.ID, Name: key.Client.Name, Enabled: true,
		Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite},
	}); err != nil {
		t.Fatal(err)
	}
	call := func(path string, input map[string]any, want int) map[string]any {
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
			t.Fatalf("%s got %d, want %d: %s", path, w.Code, want, w.Body)
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	source := insertSite(ctx, t, f.pool, "CalSrc001", "Same profile", "cal-source.example.test")
	target := insertSite(ctx, t, f.pool, "CalDst001", "Same profile", "cal-target.example.test")
	if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default)
 VALUES($1,'Existing feed','RELATIVE','/feed.xml','/feed.xml',true)`, target); err != nil {
		t.Fatal(err)
	}
	merge := map[string]any{"id": source.String(), "version": "1", "action": "redirect", "targetUrl": "https://cal-target.example.test/"}
	preview := call("preview", merge, 200)
	merge["revision"], merge["mode"], merge["key"] = preview["revision"], "manual", uuid.NewString()
	receipt := call("apply", merge, 200)
	if receipt["targetId"] != target.String() {
		t.Fatalf("merge target = %v", receipt["targetId"])
	}
	// Recreate the historical evidence that the old merge omitted. Its original
	// timestamp predates the merge, while insertion happens after that old write.
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_annotation_history
 (site_id,actor_id,site_revision,source,before_snapshot,after_snapshot,created_at)
 VALUES($1,$2,1,'ANNOTATION','{"blog_status":"UNREVIEWED"}','{"blog_status":"BLOG"}',now()-interval '1 hour')`, source, f.actor); err != nil {
		t.Fatal(err)
	}
	inspect := call("preview", map[string]any{"action": "calibrate_classification", "key": merge["key"]}, 200)
	if inspect["status"] != "ready" || inspect["targetId"] != target.String() || inspect["revision"] == "" {
		t.Fatalf("calibration preview = %#v", inspect)
	}
	call("preview", map[string]any{"action": "calibrate_classification", "key": uuid.NewString()}, 409)
	call("apply", map[string]any{"action": "calibrate_classification", "key": merge["key"], "revision": "stale"}, 409)
	// A newer manual classification on the source supersedes its old BLOG.
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_annotation_history
 (site_id,actor_id,site_revision,source,before_snapshot,after_snapshot,created_at)
 VALUES($1,$2,2,'ANNOTATION','{"blog_status":"BLOG"}','{"blog_status":"NON_BLOG"}',now()-interval '30 minutes')`, source, f.actor); err != nil {
		t.Fatal(err)
	}
	if out := call("preview", map[string]any{"action": "calibrate_classification", "key": merge["key"]}, 200); out["status"] != "no_blog_annotation" {
		t.Fatalf("stale manual BLOG was used: %#v", out)
	}
	// An effective BLOG on the destination is also sufficient, provided it
	// predates the historical merge.
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_annotation_history
 (site_id,actor_id,site_revision,source,before_snapshot,after_snapshot,created_at)
 VALUES($1,$2,1,'ANNOTATION','{"blog_status":"UNREVIEWED"}','{"blog_status":"BLOG"}',now()-interval '1 hour')`, target, f.actor); err != nil {
		t.Fatal(err)
	}
	inspect = call("preview", map[string]any{"action": "calibrate_classification", "key": merge["key"]}, 200)
	if inspect["status"] != "ready" {
		t.Fatalf("destination manual BLOG was missed: %#v", inspect)
	}
	decision := map[string]any{"action": "calibrate_classification", "key": merge["key"], "revision": inspect["revision"]}
	corrected := call("apply", decision, 200)
	retry := call("apply", decision, 200)
	if corrected["key"] != merge["key"] || corrected["targetId"] != target.String() || corrected["createdAt"] != retry["createdAt"] {
		t.Fatalf("correction retry changed receipt: first=%#v retry=%#v", corrected, retry)
	}
	var status, name string
	var feeds, receipts int
	if err := f.pool.QueryRow(ctx, `SELECT s.blog_status,p.profile->>'name',
 (SELECT count(*) FROM blog.site_feeds f WHERE f.site_id=s.id),
 (SELECT count(*) FROM site_review.site_changes c WHERE c.kind='CHECK_CLASSIFICATION' AND c.batch_id=$2)
 FROM site_registry.sites s JOIN site_review.profile_snapshots p ON p.site_id=s.id WHERE s.id=$1`, target, merge["key"]).Scan(&status, &name, &feeds, &receipts); err != nil {
		t.Fatal(err)
	}
	if status != "BLOG" || name != "Same profile" || feeds != 1 || receipts != 1 {
		t.Fatalf("calibrated target lost selected data: status=%s name=%q feeds=%d receipts=%d", status, name, feeds, receipts)
	}
	if out := call("preview", map[string]any{"action": "calibrate_classification", "key": merge["key"]}, 200); out["status"] != "already_blog" {
		t.Fatalf("completed correction not recognized: %#v", out)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='NON_BLOG',revision=revision+1 WHERE id=$1`, target); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_annotation_history
 (site_id,actor_id,site_revision,source,before_snapshot,after_snapshot)
 SELECT id,$2,revision,'ANNOTATION','{"blog_status":"BLOG"}','{"blog_status":"NON_BLOG"}' FROM site_registry.sites WHERE id=$1`, target, f.actor); err != nil {
		t.Fatal(err)
	}
	if out := call("preview", map[string]any{"action": "calibrate_classification", "key": merge["key"]}, 200); out["status"] != "later_annotation" {
		t.Fatalf("later manual decision not preserved: %#v", out)
	}
	call("apply", decision, 200)
	if err := f.pool.QueryRow(ctx, "SELECT blog_status FROM site_registry.sites WHERE id=$1", target).Scan(&status); err != nil || status != "NON_BLOG" {
		t.Fatalf("retry overwrote later annotation: %s %v", status, err)
	}

	// New merges promote both new and existing destinations before saving the
	// selected profile and moving current friends. Imported BLOG alone does not.
	insertBlogSite(ctx, t, f.pool, "CalPeer01", "Peer", "peer.example.test")
	for i, existing := range []bool{false, true} {
		short := []string{"CalNew001", "CalNew002"}[i]
		host := []string{"cal-new-one.example.test", "cal-new-two.example.test"}[i]
		destHost := []string{"cal-dest-one.example.test", "cal-dest-two.example.test"}[i]
		id := insertBlogSite(ctx, t, f.pool, short, "Annotated blog", host)
		if existing {
			insertSite(ctx, t, f.pool, "CalExist1", "Annotated blog", destHost)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_annotation_history
 (site_id,actor_id,site_revision,source,before_snapshot,after_snapshot)
 VALUES($1,$2,1,'ANNOTATION','{"blog_status":"UNREVIEWED"}','{"blog_status":"BLOG"}')`, id, f.actor); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `SELECT directory.upsert_registered_friend_link($1,'https://peer.example.test/','peer.example.test','ACTIVE')`, id); err != nil {
			t.Fatal(err)
		}
		in := map[string]any{"id": id.String(), "version": "1", "action": "redirect", "targetUrl": "https://" + destHost + "/"}
		p := call("preview", in, 200)
		if p["merged"].(map[string]any)["classification"] != "BLOG" {
			t.Fatalf("manual BLOG not preferred: %#v", p)
		}
		links, ok := p["links"].([]any)
		if !ok || len(links) != 1 || links[0].(map[string]any)["status"] != "ACTIVE" {
			t.Fatalf("friend migration missing from preview: %#v", p["links"])
		}
		in["revision"], in["mode"], in["key"] = p["revision"], "auto", uuid.NewString()
		out := call("apply", in, 200)
		var valid bool
		if err := f.pool.QueryRow(ctx, `SELECT blog_status='BLOG' AND site_review.last_profile(id)->>'name'='Annotated blog'
 AND directory.site_change_state(id)#>>'{outgoing,0,link_status}'='ACTIVE' FROM site_registry.sites WHERE id=$1`, out["targetId"]).Scan(&valid); err != nil || !valid {
			t.Fatalf("new merge lost classification/profile/friends: %v", err)
		}
	}
	if _, err := f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead}}); err != nil {
		t.Fatal(err)
	}
	call("apply", decision, 403)
}
