//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/features/siteaudit"

	"github.com/google/uuid"
)

func TestSiteCheckEdit(t *testing.T) {
	f := newCredentialFixture(t)
	ctx := t.Context()
	siteaudit.RegisterSiteChecks(f.router.API, siteaudit.NewRepository(f.pool), f.service, f.redis, nil)
	key := f.create(t, apikey.AudienceInternal)
	grant := func(scopes ...apikey.Scope) {
		t.Helper()
		if _, err := f.service.UpdateClient(ctx, apikey.UpdateClientRecord{ID: key.Client.ID, Name: key.Client.Name, Enabled: true, Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
	}
	type obj = map[string]any
	call := func(path string, in obj, want int) obj {
		t.Helper()
		var body bytes.Buffer
		method := "GET"
		if in != nil {
			method = "POST"
			if err := json.NewEncoder(&body).Encode(in); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, "/api/internal/v1/site-checks/"+path, &body)
		req.Header.Set("Authorization", "Bearer "+key.Token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		req.Header.Set("X-HeyBlog-Ingress", "nginx")
		f.router.Internal.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d, want %d: %s", path, w.Code, want, w.Body)
		}
		var out obj
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	id := insertBlogSite(ctx, t, f.pool, "Edit00001", "Original", "edit.example.test")
	peer := insertBlogSite(ctx, t, f.pool, "Edit00002", "Peer", "peer.example.test")
	var feed string
	if err := f.pool.QueryRow(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($1,'Feed','RELATIVE','/old.xml','/old.xml',true) RETURNING id::text`, id).Scan(&feed); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO operations.feed_documents(feed_id,etag) VALUES($1,'keep')`, feed); err != nil {
		t.Fatal(err)
	}
	path := "sites/" + id.String()
	grant(apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite)
	for _, retired := range []string{"calibration-preview", "calibration-apply", "resource-calibration-preview", "resource-calibration-apply"} {
		call(retired, obj{}, 404)
	}
	detail := call(path, nil, 200)
	if detail["canEdit"] != false || detail["version"] != "1" {
		t.Fatalf("initial detail: %v", detail)
	}
	options := call("options", nil, 200)
	if len(options["cascades"].([]any)) == 0 {
		t.Fatal("no category options")
	}
	patch := obj{"name": "Updated", "summary": "Profile", "isAiOperated": true, "url": "https://edit.example.test/blog/",
		"feeds":     []obj{{"id": feed, "name": "Feed", "url": "https://edit.example.test/new.xml?q=1", "format": "ATOM", "is_enabled": true, "is_default": true}},
		"resources": []obj{{"kind": "SITEMAP", "url": "https://edit.example.test/sitemap.xml"}},
		"outgoing":  []obj{{"target_url": "https://peer.example.test/", "link_status": "ACTIVE"}}}
	preview := obj{"id": id.String(), "version": detail["version"], "action": "edit", "friendVersion": detail["friendVersion"], "patch": patch}
	grant(apikey.ScopeSiteCheckWrite, apikey.ScopeSiteCheckEdit)
	call(path, nil, 403)
	call("options", nil, 403)
	call("preview", preview, 403)
	grant(apikey.ScopeSiteCheckRead)
	p := call("preview", preview, 200)
	if p["skip"] != false || p["merged"].(obj)["name"] != "Updated" || call(path, nil, 200)["version"] != "1" {
		t.Fatalf("preview = %v", p)
	}
	decision := obj{"id": id.String(), "version": "1", "action": "edit", "friendVersion": detail["friendVersion"], "patch": patch, "key": uuid.NewString(), "mode": "manual", "reason": "Verified corrections", "revision": p["revision"]}
	call("apply", decision, 403)
	grant(apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite)
	call("apply", decision, 403)
	grant(apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckEdit)
	call("apply", decision, 403)
	grant(apikey.ScopeSiteCheckRead, apikey.ScopeSiteCheckWrite, apikey.ScopeSiteCheckEdit)
	decision["mode"] = "auto"
	call("apply", decision, 422)
	decision["mode"] = "manual"
	patch["name"] = "Other"
	call("apply", decision, 409)
	patch["name"] = "Updated"
	for _, invalid := range []obj{{"url": "https://other.example.test/"}, {"name": "Valid", "summary": nil}, {"name": "Valid", "tags": nil}, {"notAField": true}, {"name": " "}, {"visibility": "REMOVED"}, {"feeds": []obj{{"id": uuid.NewString(), "name": "Feed", "url": "/bad", "is_enabled": true, "is_default": true, "format": "ATOM"}}}, {"outgoing": []obj{{"target_url": "https://edit.example.test/", "link_status": "ACTIVE"}}}} {
		preview["patch"] = invalid
		call("preview", preview, 422)
	}
	preview["patch"] = patch
	preview["targetUrl"] = "https://peer.example.test/"
	call("preview", preview, 422)
	delete(preview, "targetUrl")
	first := call("apply", decision, 200)
	retry := call("apply", decision, 200)
	if first["key"] != decision["key"] || retry["createdAt"] != first["createdAt"] {
		t.Fatal("retry changed receipt")
	}
	patch["name"] = "Changed"
	call("apply", decision, 409)
	call("preview", preview, 409)
	history := call("history?key="+decision["key"].(string), nil, 200)
	if len(history["items"].([]any)) != 1 {
		t.Fatal("missing or duplicate receipt")
	}
	detail = call(path, nil, 200)
	profile := detail["site"].(obj)
	if detail["canEdit"] != true || detail["version"] != "2" || profile["name"] != "Updated" || profile["summary"] != "Profile" || profile["isAiOperated"] != true || len(profile["outgoing"].([]any)) != 1 || len(profile["resources"].([]any)) != 1 {
		t.Fatalf("saved = %v", detail)
	}
	var retained bool
	if err := f.pool.QueryRow(ctx, `SELECT f.url_ref='/new.xml?q=1' AND f.format='ATOM' AND d.etag='keep' FROM blog.site_feeds f JOIN operations.feed_documents d ON d.feed_id=f.id WHERE f.id=$1`, feed).Scan(&retained); err != nil || !retained {
		t.Fatalf("feed history lost: %v", err)
	}
	preview["friendVersion"], preview["version"] = detail["friendVersion"], detail["version"]
	preview["patch"] = obj{"resources": []obj{}, "summary": ""}
	p = call("preview", preview, 200)
	preview["revision"], preview["key"], preview["mode"], preview["reason"] = p["revision"], uuid.NewString(), "manual", "Clear obsolete data"
	if _, err := f.pool.Exec(ctx, `SELECT directory.upsert_registered_friend_link($1,$2,'edit.example.test','ACTIVE')`, peer, profile["url"]); err != nil {
		t.Fatal(err)
	}
	call("apply", preview, 409)
	detail = call(path, nil, 200)
	preview["friendVersion"] = detail["friendVersion"]
	delete(preview, "revision")
	delete(preview, "mode")
	delete(preview, "key")
	delete(preview, "reason")
	p = call("preview", preview, 200)
	preview["revision"], preview["key"], preview["mode"], preview["reason"] = p["revision"], uuid.NewString(), "manual", "Clear obsolete data"
	call("apply", preview, 200)
	after := call(path, nil, 200)["site"].(obj)
	if after["summary"] != "" || len(after["resources"].([]any)) != 0 || len(after["feeds"].([]any)) != 1 || after["name"] != "Updated" {
		t.Fatalf("partial update: %v", after)
	}

	change := func(fields obj) obj {
		t.Helper()
		current := call(path, nil, 200)
		req := obj{"id": id.String(), "version": current["version"], "friendVersion": current["friendVersion"], "action": "edit", "patch": fields}
		result := call("preview", req, 200)
		if result["skip"] == true {
			return result
		}
		req["revision"], req["key"], req["mode"], req["reason"] = result["revision"], uuid.NewString(), "manual", "Review site"
		call("apply", req, 200)
		return result
	}
	if change(obj{"name": " Updated "})["skip"] != true {
		t.Fatal("normalized no-op created a revision")
	}
	// A URL and default swap must keep each subscription's original history.
	original := after["feeds"].([]any)[0].(obj)
	extra := obj{"name": "Another", "url": "https://edit.example.test/another.xml", "format": "RSS", "is_enabled": true, "is_default": false}
	change(obj{"feeds": []obj{original, extra}})
	feeds := call(path, nil, 200)["site"].(obj)["feeds"].([]any)
	if len(feeds) != 2 {
		t.Fatal("missing second feed")
	}
	for _, v := range feeds {
		entry := v.(obj)
		if entry["id"] == feed {
			entry["url"], entry["is_default"] = extra["url"], false
		} else {
			entry["url"], entry["is_default"] = original["url"], true
		}
	}
	change(obj{"feeds": feeds})
	if err := f.pool.QueryRow(ctx, `SELECT f.url_ref='/another.xml' AND NOT f.is_default AND d.etag='keep' FROM blog.site_feeds f JOIN operations.feed_documents d ON d.feed_id=f.id WHERE f.id=$1`, feed).Scan(&retained); err != nil || !retained {
		t.Fatalf("feed swap lost history: %v", err)
	}
	var tag, program string
	if err := f.pool.QueryRow(ctx, `INSERT INTO taxonomy.tags(name) VALUES('Editorial') RETURNING id::text`).Scan(&tag); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `INSERT INTO taxonomy.software_components(name,normalized_name) VALUES('Test program','test-program') RETURNING id::text`).Scan(&program); err != nil {
		t.Fatal(err)
	}
	category := options["cascades"].([]any)[0].(obj)["id"]
	change(obj{"category": category, "tags": []obj{{"id": tag, "role": "TERTIARY"}}, "components": []obj{{"id": program, "role": "SITE_PROGRAM"}}})
	saved := call(path, nil, 200)["site"].(obj)
	if saved["category"] != category || len(saved["tags"].([]any)) != 1 || len(saved["components"].([]any)) != 1 {
		t.Fatalf("catalog changes: %v", saved)
	}
	change(obj{"tags": []obj{}, "components": []obj{}})
	saved = call(path, nil, 200)["site"].(obj)
	if len(saved["tags"].([]any))+len(saved["components"].([]any)) != 0 {
		t.Fatal("catalog selections retained")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE taxonomy.software_components SET is_enabled=false WHERE id=$1`, program); err != nil {
		t.Fatal(err)
	}
	current := call(path, nil, 200)
	call("preview", obj{"id": id.String(), "version": current["version"], "friendVersion": current["friendVersion"], "action": "edit", "patch": obj{"components": []obj{{"id": program, "role": "SITE_PROGRAM"}}}}, 422)
	demotion := change(obj{"classification": "NON_BLOG"})
	if !slices.Contains(demotion["impacts"].([]any), any("archive_links")) || call(path, nil, 200)["site"].(obj)["classification"] != "NON_BLOG" {
		t.Fatal("missing archive warning or classification")
	}
	change(obj{"classification": "BLOG"})
	if call(path, nil, 200)["site"].(obj)["classification"] != "BLOG" {
		t.Fatal("blog was not restored")
	}
}
