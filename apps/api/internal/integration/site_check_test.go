//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/siteaudit"
	"heyblog-api/internal/features/taskcenter"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestSiteChecks(t *testing.T) {
	f := newCredentialFixture(t)
	ctx := t.Context()
	master := make([]byte, 32)
	tasks := taskcenter.NewRepository(f.pool, time.Now).WithRuntime(master, false)
	signer := taskcenter.NewSigning(tasks, master)
	if err := signer.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	pairTaskEdges(t, tasks, f.pool, f.actor)
	taskcenter.RegisterRoutes(f.router.API, taskcenter.Routes{Repository: tasks, Signing: signer, Redis: f.redis, WebToken: credentialWebToken})
	siteaudit.RegisterSiteChecks(f.router.API, siteaudit.NewRepository(f.pool), f.service, f.redis, signer)
	key := f.create(t, apikey.AudienceInternal)
	grant := func(scopes ...apikey.Scope) {
		t.Helper()
		_, err := f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: scopes})
		if err != nil {
			t.Fatal(err)
		}
	}
	type object = map[string]any
	call := func(path string, in object, want int) object {
		t.Helper()
		method := "GET"
		if in != nil {
			method = "POST"
		}
		b, _ := json.Marshal(in)
		req := httptest.NewRequest(method, "/api/internal/v1/site-checks/"+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key.Token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d, expected %d: %s", path, w.Code, want, w.Body)
		}
		var result object
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	call("sites", nil, 403)
	grant(apikey.ScopeSiteCheckRead)
	src := insertBlogSite(ctx, t, f.pool, "Check0001", "First", "first.example.test")
	if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES ($1,'RSS','RELATIVE','/feed.xml','/feed.xml',true)`, src); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO site_relations.site_claims(site_id,user_id,address,method) VALUES ($1,$2,'https://first.example.test/','BLOGSCLUB')", src, f.actor); err != nil {
		t.Fatal(err)
	}
	const original = "https://first.example.test/"
	const dest = "https://second.example.test/"

	permit := object{"id": src.String(), "version": "1", "platform": "CF", "method": "GET", "url": original}
	permit["url"] = dest
	call("authorize", permit, 422)
	permit["url"] = original
	permit["headers"] = object{"User-Agent": "custom"}
	call("authorize", permit, 422)
	permit["headers"] = object{"Accept-Language": "zh-CN"}
	first := call("authorize", permit, 200)
	if first["headers"].(object)["Accept-Language"] != "zh-CN" {
		t.Fatal("first hop lost custom headers")
	}
	if first["token"] == "" || first["endpoint"] != "https://edge.example.test/v1/execute" || len(first["headers"].(object)) == 0 {
		t.Fatal("incomplete permit")
	}
	permit["parent"] = first["attempt"]
	permit["url"] = dest

	call("authorize", permit, 422)
	edgeCall := func(path string, in object, want int) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(in)
		req := httptest.NewRequest("POST", "/api/edge/"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("edge %s got %d, expected %d", path, w.Code, want)
		}
		return w
	}
	consume := func(token any) string {
		t.Helper()
		return edgeCall("consume", object{"token": token}, 204).Header().Get("X-HeyBlog-Continuation")
	}
	receiptPath := "delivery?attempt=" + first["attempt"].(string)
	if call(receiptPath, nil, 200)["consumed"] != false {
		t.Fatal("authorization was counted as delivery")
	}
	reportLimit := object{"attempt": first["attempt"], "platformStatus": 200, "status": 429, "retry": 0, "retryAfter": "30"}
	call("cooldown", reportLimit, 409)
	advance := object{"url": original, "continuation": consume(first["token"]), "status": 301, "location": dest, "durationMs": 1}
	if call(receiptPath, nil, 200)["consumed"] != true {
		t.Fatal("missing consumption receipt")
	}
	var second object
	if err := json.Unmarshal(edgeCall("advance", advance, 200).Body.Bytes(), &second); err != nil || second["url"] != dest || second["token"] == first["token"] || second["attempt"] == first["attempt"] {
		t.Fatal("expected a new bound permit")
	}
	if second["headers"].(object)["Accept-Language"] != "zh-CN" {
		t.Fatal("redirect lost custom headers")
	}
	edgeCall("advance", advance, 401)
	advance["url"], advance["location"], advance["continuation"] = dest, original, consume(second["token"])
	edgeCall("advance", advance, 401)
	if at := call("cooldown", reportLimit, 200)["retryAt"]; at == nil || call("cooldown", reportLimit, 200)["retryAt"] != at {
		t.Fatal("missing cooldown deadline")
	}
	// The final consumed URL was on a different host. The original is still available.
	delete(permit, "parent")
	permit["url"] = original
	advance["url"], advance["location"], advance["continuation"] = original, dest, consume(call("authorize", permit, 200)["token"])
	if len(call("sites?scope=blog", nil, 200)["sites"].([]any)) != 1 {
		t.Fatal("expected one confirmed blog")
	}
	call("sites?scope=wrong", nil, 422)
	in := object{"id": src.String(), "version": "1", "action": "redirect", "targetUrl": dest}
	preview := call("preview", in, 200)
	if preview["targetExists"] != false {
		t.Fatal("new site reported as existing")
	}
	in["revision"] = preview["revision"]
	in["mode"] = "auto"
	in["key"] = uuid.NewString()
	call("apply", in, 403)
	grant(apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite)
	result := call("apply", in, 200)
	edgeCall("advance", advance, 409)
	if len(call("sites?scope=blog", nil, 200)["sites"].([]any)) != 0 {
		t.Fatal("unreviewed target in blog scope")
	}
	call("apply", in, 200)
	q := dbgen.New(f.pool)
	if _, err := q.ClaimSite(ctx, "Check0001"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("redirected claim %v", err)
	}
	if _, err := q.LockClaimSite(ctx, "Check0001"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("locked claim %v", err)
	}
	if _, err := q.GetSiteOutboundTarget(ctx, "Check0001"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("outbound %v", err)
	}
	if site, err := q.GetSiteByID(ctx, src); err != nil || !site.Redirected {
		t.Fatalf("missing redirect marker %v", err)
	}
	if page, err := tasks.Blogs(ctx, taskcenter.BlogQuery{Page: 1, PageSize: 10, IncludeHidden: true}); err != nil || page.Total != 0 {
		t.Fatalf("monitor includes old site %v", err)
	}
	var cancelled bool
	if err := f.pool.QueryRow(ctx, "SELECT status='CANCELLED' FROM site_relations.site_claims WHERE site_id=$1", src).Scan(&cancelled); err != nil || !cancelled {
		t.Fatalf("pending claim %v", err)
	}
	counts, err := q.CountDirectorySitesByStatus(ctx, dbgen.CountDirectorySitesByStatusParams{TechnologyNames: []string{}, AccessScopes: []string{}, FeedMode: "any"})
	if err != nil || counts.AbnormalCount != 0 {
		t.Fatalf("directory counts %+v %v", counts, err)
	}
	call("history", nil, 422)
	history := call("history?key="+result["key"].(string), nil, 200)
	if len(history["items"].([]any)) != 1 || result["preview"] != nil || result["decision"] != nil || result["client"] != nil || result["digest"] != nil {
		t.Fatal("unexpected receipt")
	}
	initial := key
	expiry := time.Now().Add(time.Hour)
	other, err := f.service.CreateClient(ctx, apikey.CreateClientRequest{Name: "Independent maintenance", Audience: apikey.AudienceInternal, Scopes: []apikey.Scope{apikey.ScopeSiteCheckRead}, ExpiresAt: &expiry, CreatedBy: f.actor})
	if err != nil {
		t.Fatal(err)
	}
	key = other
	if len(call("history?key="+result["key"].(string), nil, 200)["items"].([]any)) != 0 {
		t.Fatal("another client's receipt was visible")
	}
	key = initial
	var clean bool
	if err := f.pool.QueryRow(ctx, "SELECT NOT ((after_state->'check') ?| ARRAY['preview','decision','cf','eo']) FROM site_review.site_changes WHERE batch_id=$1", result["key"]).Scan(&clean); err != nil || !clean {
		t.Fatal("inspection saved", err)
	}

	if len(call("sites", nil, 200)["sites"].([]any)) != 1 {
		t.Fatal("redirected source still listed")
	}
	var status, name string
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT blog_status,site_review.last_profile(id)->>'name' FROM site_registry.sites WHERE normalized_host='second.example.test'`).Scan(&status, &name); err != nil || status != "UNREVIEWED" || name != "First" {
		t.Fatalf("prefill %s %s %v", status, name, err)
	}

	const next = "https://fourth.example.test/"
	third := insertBlogSite(ctx, t, f.pool, "Check0003", "Blog", "third.example.test")
	fourth := insertBlogSite(ctx, t, f.pool, "Check0004", "Blog", "fourth.example.test")
	fifth := insertBlogSite(ctx, t, f.pool, "Check0005", "Peer", "peer.example.test")
	link := func(id, host, status string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `SELECT site_relations.record_import_friend_link($1,$2,$3,$4)`, id, "https://"+host+"/", host, status); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_resources(site_id,kind,location_type,url_ref,url_key) VALUES($1,'SITEMAP','RELATIVE','/rss','/rss')`, third); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Feed','RELATIVE','/rss','/rss',true)`, fourth); err != nil {
		t.Fatal(err)
	}
	link(third.String(), "peer.example.test", "ACTIVE")
	link(fifth.String(), "third.example.test", "INACTIVE")

	in = object{"id": third.String(), "version": "1", "action": "redirect", "targetUrl": next}
	preview = call("preview", in, 200)
	in["revision"] = preview["revision"]
	in["mode"] = "auto"
	in["key"] = uuid.NewString()
	link(fourth.String(), "peer.example.test", "INACTIVE")
	call("apply", in, 409)
	delete(in, "mode")
	delete(in, "key")
	delete(in, "revision")
	in["choices"] = object{"out:peer.example.test": "source", "resources": "source"}
	preview = call("preview", in, 200)
	if len(preview["issues"].([]any)) != 1 {
		t.Fatal("missing feed and resource collision")
	}
	in["revision"] = preview["revision"]
	in["mode"] = "manual"
	in["key"] = uuid.NewString()
	call("apply", in, 422)
	if err := f.pool.QueryRow(ctx, `SELECT revision FROM site_registry.sites WHERE id=$1`, fourth).Scan(&count); err != nil || count != 1 {
		t.Fatalf("destination revision after rollback %d %v", count, err)
	}
	in["choices"] = object{"out:peer.example.test": "source", "resources": "target"}
	delete(in, "key")
	delete(in, "mode")
	delete(in, "revision")
	in["revision"] = call("preview", in, 200)["revision"]
	in["key"] = uuid.NewString()
	in["mode"] = "manual"
	call("apply", in, 200)
	var out, incoming string
	if err := f.pool.QueryRow(ctx, `SELECT directory.site_change_state($1)#>>'{outgoing,0,link_status}',directory.site_change_state($1)#>>'{incoming,0,link_status}'`, fourth).Scan(&out, &incoming); err != nil || out != "ACTIVE" || incoming != "INACTIVE" {
		t.Fatalf("migrated edges %s %s %v", out, incoming, err)
	}

	in = object{"id": fourth.String(), "version": "2", "action": "invalid"}
	preview = call("preview", in, 200)
	in["revision"] = preview["revision"]
	in["mode"] = "auto"
	in["key"] = uuid.NewString()
	call("apply", in, 422)
	in["mode"] = "manual"
	call("apply", in, 200)
	verifyArchive := func() {
		t.Helper()
		var archived bool
		if err := f.pool.QueryRow(ctx, `
			SELECT non_blog_reference #>> '{outgoing,0,link_status}'='ACTIVE'
			    AND non_blog_reference #>> '{incoming,0,link_status}'='INACTIVE'
			    AND non_blog_reference #>> '{incoming,0,source_url}'='https://peer.example.test/'
			    AND NOT EXISTS(SELECT FROM directory.annotation_outgoing_links(id))
			    AND NOT EXISTS(SELECT FROM directory.annotation_incoming_links(normalized_host))
			  FROM site_registry.sites WHERE id=$1`, fourth).Scan(&archived); err != nil || !archived {
			t.Fatalf("invalid URL did not retain both original directions in the archive: %v", err)
		}
	}
	verifyArchive()
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM blog.site_feeds WHERE site_id=$1 AND url_ref='/feed.xml'`, result["targetId"]).Scan(&count); err != nil || count != 1 {
		t.Fatalf("prefill feeds %d %v", count, err)
	}
	var feedID string
	if err := f.pool.QueryRow(ctx, "INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Peer','RELATIVE','/rss','/rss',true) RETURNING id::text", fifth).Scan(&feedID); err != nil {
		t.Fatal(err)
	}
	const moved = "https://peer.example.test/blog/"

	in = object{"id": fifth.String(), "version": "1", "action": "redirect", "targetUrl": moved}
	preview = call("preview", in, 200)
	if len(preview["unresolved"].([]any)) != 0 {
		t.Fatal("homepage move created a feed conflict")
	}
	in["revision"] = call("preview", in, 200)["revision"]
	in["mode"] = "manual"
	in["key"] = uuid.NewString()
	if call("apply", in, 200)["targetId"] != fifth.String() {
		t.Fatal("same host changed ID")
	}
	var ref string
	if err := f.pool.QueryRow(ctx, "SELECT url_ref FROM blog.site_feeds WHERE id=$1 AND site_id=$2", feedID, fifth).Scan(&ref); err != nil || ref != "/rss" {
		t.Fatalf("feed history lost %q %v", ref, err)
	}
	verifyArchive()
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_review.site_audits(lookup_secret_hash,action,site_id,base_revision,base_snapshot,proposed_snapshot,request_reason)
 VALUES(decode(repeat('fa',32),'hex'),'DELETE',$1,2,'{}','{}','pending')`, fifth); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_registry.sites(short_id,normalized_host) SELECT 'Pages'||lpad(i::text,4,'0'),'page'||i||'.example.test' FROM generate_series(1,102) i`); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for path := "sites"; path != ""; {
		page := call(path, nil, 200)
		for _, value := range page["sites"].([]any) {
			id := value.(object)["id"].(string)
			if seen[id] || id == fifth.String() || id == src.String() || id == third.String() {
				t.Fatal("duplicate or excluded site")
			}
			seen[id] = true
		}
		path = ""
		if page["cursor"] != "" {
			path = "sites?cursor=" + page["cursor"].(string)
		}
	}
	if len(seen) != 104 {
		t.Fatalf("got %d sites", len(seen))
	}
	t.Run("HTTP fallback and manual downgrade", func(t *testing.T) {
		id := insertBlogSite(ctx, t, f.pool, "CheckH001", "Fallback", "fallback.example.test")
		const httpsURL = "https://fallback.example.test/"
		const httpURL = "http://fallback.example.test/"
		grantInput := object{"id": id.String(), "version": "1", "platform": "EO", "method": "GET", "url": httpsURL}
		fallback := object{"id": id.String(), "version": "1", "platform": "EO", "method": "GET", "url": httpURL, "httpFallback": true}
		call("authorize", fallback, 422)
		for _, bad := range []string{"http://other.example.test/", httpURL + "other"} {
			fallback["parent"] = call("authorize", grantInput, 200)["attempt"]
			fallback["url"] = bad
			call("authorize", fallback, 422)
		}
		fallback["url"] = httpURL
		fallback["parent"] = call("authorize", grantInput, 200)["attempt"]
		httpPermit := call("authorize", fallback, 200)
		call("authorize", fallback, 409)
		fallback["parent"] = httpPermit["attempt"]
		call("authorize", fallback, 409)
		change := object{"id": id.String(), "version": "1", "action": "redirect", "targetUrl": httpURL}
		change["revision"] = call("preview", change, 200)["revision"]
		change["mode"], change["key"] = "auto", uuid.NewString()
		call("apply", change, 422)
		change["mode"] = "manual"
		call("apply", change, 200)
		var scheme, oldURL string
		err := f.pool.QueryRow(ctx, `SELECT s.scheme,c.after_state->'check'->>'originalUrl' FROM site_registry.sites s
		 JOIN site_review.site_changes c ON s.id=c.site_id WHERE s.id=$1 AND c.kind='SITE_ADDRESS'`, id).Scan(&scheme, &oldURL)
		if err != nil || scheme != "http" || oldURL != httpsURL {
			t.Fatalf("HTTP downgrade or address history missing: %v", err)
		}
		origin := object{"id": id.String(), "version": "2", "platform": "CF", "method": "GET", "url": httpURL}
		grant := call("authorize", origin, 200)
		upgrade := object{"id": id.String(), "version": "2", "platform": "CF", "method": "GET", "url": httpsURL, "parent": grant["attempt"], "httpsUpgrade": true}
		current := httpURL
		for i := 1; i <= 11; i++ {
			next := fmt.Sprintf("http://new.example.test/%d", i)
			input := object{"url": current, "continuation": consume(grant["token"]), "status": 307, "location": next, "durationMs": 1}
			if i == 11 {
				edgeCall("advance", input, 401)
				break
			}
			if err := json.Unmarshal(edgeCall("advance", input, 200).Body.Bytes(), &grant); err != nil {
				t.Fatal(err)
			}
			current = next
		}
		upgrade["url"] = "https://new.example.test/10"
		upgrade["platform"] = "EO"
		call("authorize", upgrade, 409)
		upgrade["platform"] = "CF"
		call("authorize", upgrade, 200)
		call("authorize", upgrade, 409)
		upgrade["parent"] = call("authorize", origin, 200)["attempt"]
		call("authorize", upgrade, 409)
		for i, target := range []string{httpURL + "new/", httpsURL + "new/"} {
			update := object{"id": id.String(), "version": fmt.Sprint(i + 2), "action": "redirect", "targetUrl": target}
			update["revision"] = call("preview", update, 200)["revision"]
			update["mode"], update["key"] = "auto", uuid.NewString()
			call("apply", update, 200)
		}
	})
	t.Run("external resources follow site origin and retain feed history", func(t *testing.T) {
		id := insertBlogSite(ctx, t, f.pool, "CheckE001", "External", "external.example.test")
		if _, err := f.pool.Exec(ctx, "UPDATE site_registry.sites SET scheme='http',base_path='/old/' WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		var externalID string
		if err := f.pool.QueryRow(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,external_url,url_key,is_default)
 VALUES($1,'External','EXTERNAL','https://cdn.example/old/feed','https://cdn.example/old/feed',true) RETURNING id::text`, id).Scan(&externalID); err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{
			`INSERT INTO operations.feed_documents(feed_id,etag) VALUES($1,'retained')`,
			`INSERT INTO operations.feed_items(feed_id,item_key,title,url,published) VALUES($1,'item','Title','https://cdn.example/post','2026-01-01')`,
		} {
			if _, err := f.pool.Exec(ctx, query, externalID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default)
 VALUES($1,'Relative','RELATIVE','/relative/feed','/relative/feed',false)`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_resources(site_id,kind,location_type,external_url,url_key)
 VALUES($1,'LINK_PAGE','EXTERNAL','http://links.example/friends?q=1','http://links.example/friends?q=1')`, id); err != nil {
			t.Fatal(err)
		}
		same := object{"id": id.String(), "version": "2", "action": "redirect", "targetUrl": "http://external.example.test/old"}
		unchanged := call("preview", same, 200)
		if unchanged["skip"] != true || unchanged["source"].(object)["url"] != unchanged["merged"].(object)["url"] {
			t.Fatal("slash-only change must keep the stored address")
		}
		same["mode"], same["key"], same["revision"] = "manual", uuid.NewString(), unchanged["revision"]
		call("apply", same, 409)
		change := object{"id": id.String(), "version": "2", "action": "redirect", "targetUrl": "https://external.example.test/new/"}
		p := call("preview", change, 200)
		merged := p["merged"].(object)
		for _, v := range merged["feeds"].([]any) {
			feed := v.(object)
			want := "https://external.example.test/relative/feed"
			if feed["id"] == externalID {
				want = "https://external.example.test/old/feed"
			}
			if feed["url"] != want {
				t.Fatalf("incorrect feed preview: %v", feed)
			}
		}
		if got := merged["resources"].([]any)[0].(object)["url"]; got != "https://external.example.test/friends?q=1" {
			t.Fatalf("incorrect resource preview: %v", got)
		}
		change["revision"], change["mode"], change["key"] = p["revision"], "auto", uuid.NewString()
		call("apply", change, 200)
		var retained bool
		if err := f.pool.QueryRow(ctx, `SELECT f.location_type='RELATIVE' AND f.external_url IS NULL AND f.url_ref='/old/feed' AND f.url_key=f.url_ref AND d.etag='retained'
 AND EXISTS(SELECT 1 FROM operations.feed_items i WHERE i.feed_id=f.id AND i.item_key='item')
 FROM blog.site_feeds f JOIN operations.feed_documents d ON d.feed_id=f.id WHERE f.id=$1 AND f.site_id=$2`, externalID, id).Scan(&retained); err != nil || !retained {
			t.Fatalf("feed identity/history lost: %v", err)
		}
		if err := f.pool.QueryRow(ctx, `SELECT location_type='RELATIVE' AND external_url IS NULL AND url_ref='/friends?q=1' FROM blog.site_resources WHERE site_id=$1`, id).Scan(&retained); err != nil || !retained {
			t.Fatalf("resource origin not updated: %v", err)
		}
	})
	t.Run("external path collision blocks writes", func(t *testing.T) {
		id := insertBlogSite(ctx, t, f.pool, "CheckE002", "Collision", "collision.example.test")
		if _, err := f.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,external_url,url_key,is_default)
 VALUES($1,'First','EXTERNAL','https://first.example/feed','https://first.example/feed',true),
 ($1,'Second','EXTERNAL','https://second.example/feed','https://second.example/feed',false)`, id); err != nil {
			t.Fatal(err)
		}
		change := object{"id": id.String(), "version": "1", "action": "redirect", "targetUrl": "https://collision.example.test/new/"}
		p := call("preview", change, 200)
		if len(p["issues"].([]any)) == 0 {
			t.Fatal("missing normalized path collision")
		}
		change["revision"], change["mode"], change["key"] = p["revision"], "auto", uuid.NewString()
		call("apply", change, 422)
		var unchanged bool
		if err := f.pool.QueryRow(ctx, `SELECT base_path='/' AND revision=1 AND (SELECT count(*) FROM blog.site_feeds WHERE site_id=$1 AND location_type='EXTERNAL')=2 FROM site_registry.sites WHERE id=$1`, id).Scan(&unchanged); err != nil || !unchanged {
			t.Fatalf("collision changed stored data: %v", err)
		}
	})
	// Choosing a new homepage path preserves otherwise identical feeds.
	from := insertBlogSite(ctx, t, f.pool, "Check0006", "Shared", "left.example.test")
	to := insertBlogSite(ctx, t, f.pool, "Check0007", "Shared", "right.example.test")
	for _, id := range []pgtype.UUID{from, to} {
		if _, err := f.pool.Exec(ctx, "INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Feed','RELATIVE','/feed.xml','/feed.xml',true)", id); err != nil {
			t.Fatal(err)
		}
	}
	in = object{"id": from.String(), "version": "1", "action": "redirect", "targetUrl": "https://right.example.test/new/"}
	preview = call("preview", in, 200)
	if fields := preview["conflicts"].([]any); len(fields) != 1 || fields[0] != "url" {
		t.Fatalf("initial conflicts %v", fields)
	}
	in["choices"] = object{"url": "source"}
	preview = call("preview", in, 200)
	if fields := preview["unresolved"].([]any); len(fields) != 0 {
		t.Fatalf("dynamic conflicts %v", fields)
	}
	in["choices"] = object{"url": "source"}
	in["revision"] = call("preview", in, 200)["revision"]
	in["mode"] = "manual"
	in["key"] = uuid.NewString()
	call("apply", in, 200)
	// A nested move temporarily occupies the second feed's original key.
	if _, err := f.pool.Exec(ctx, "INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Nested','RELATIVE','/new/sub/feed.xml','/new/sub/feed.xml',false)", to); err != nil {
		t.Fatal(err)
	}
	in = object{"id": to.String(), "version": "2", "action": "redirect", "targetUrl": "https://right.example.test/blog/"}
	in["revision"] = call("preview", in, 200)["revision"]
	in["mode"] = "auto"
	in["key"] = uuid.NewString()
	call("apply", in, 200)
	if _, err := f.pool.Exec(ctx, "UPDATE blog.site_feeds SET url_ref='/blog/feed.xml',url_key='/blog/feed.xml' WHERE site_id=$1 AND is_default", to); err != nil {
		t.Fatal(err)
	}
	in = object{"id": to.String(), "version": "3", "action": "redirect", "targetUrl": "https://right.example.test/blog/sub/"}
	in["revision"] = call("preview", in, 200)["revision"]
	in["mode"] = "auto"
	in["key"] = uuid.NewString()
	call("apply", in, 200)
	service := databasebackup.New(f.pool)
	file, err := service.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	info, err := service.Inspect(ctx, file, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Restore(ctx, file, f.actor, info.SHA256, f.actor); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM site_review.site_changes WHERE kind='SITE_REDIRECT' AND after_state->'check'->>'key'=$1`, result["key"]).Scan(&count); err != nil || count != 1 {
		t.Fatalf("restored receipts %d %v", count, err)
	}
	verifyArchive()
}

func TestRedirectLifecycleUpgrade(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	if _, err := f.provider.UpTo(ctx, 41); err != nil {
		t.Fatal(err)
	}
	old := insertBlogSite(ctx, t, f.pool, "Retire001", "Old", "retire.example.test")
	other := insertBlogSite(ctx, t, f.pool, "Retain001", "Hidden", "retain.example.test")
	var userID string
	if err := f.pool.QueryRow(ctx, "INSERT INTO identity.users(email,username,display_name) VALUES('old@example.test','old_user','Owner') RETURNING id::text").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []pgtype.UUID{old, other} {
		if _, err := f.pool.Exec(ctx, "UPDATE site_registry.sites SET visibility='HIDDEN',visibility_reason='Maintenance' WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "INSERT INTO site_relations.site_claims(site_id,user_id,address,method,status,evidence,verified_at) VALUES($1,$2,'https://example.test/','MANUAL','VERIFIED','Public proof',now())", id, userID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,after_state) VALUES($1,'SITE_REDIRECT','manual',2,'{}'),($2,'SITE_ADDRESS','manual',2,'{}')", old, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[pgtype.UUID]string{old: "CANCELLED", other: "VERIFIED"} {
		var got string
		if err := f.pool.QueryRow(ctx, "SELECT status FROM site_relations.site_claims WHERE site_id=$1", id).Scan(&got); err != nil || got != want {
			t.Fatalf("legacy claim %s want %s %v", got, want, err)
		}
	}
	q := dbgen.New(f.pool)
	counts, err := q.CountDirectorySitesByStatus(ctx, dbgen.CountDirectorySitesByStatusParams{TechnologyNames: []string{}, AccessScopes: []string{}, FeedMode: "any"})
	if err != nil || counts.AbnormalCount != 1 {
		t.Fatalf("hidden sites %+v %v", counts, err)
	}
	if _, err := q.ClaimSite(ctx, "Retain001"); err != nil {
		t.Fatalf("ordinary hidden site lost: %v", err)
	}
}
