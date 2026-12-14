package webtor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	kidsID   = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	itemHash = "08ada5a7a6183aae1e09d831df6748d566095a10"
)

// One request as the server saw it.
type seenRequest struct {
	method, path, contentType, body string
}

// replying answers every request with status and body, recording each.
func replying(status int, body string, seen *[]seenRequest) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*seen = append(*seen, seenRequest{r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(b)})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func TestCollectionMethods(t *testing.T) {
	ctx := context.Background()
	const kids = `{"id":"` + kidsID + `","name":"Kids","items_count":0,"created_at":"2026-12-13T10:00:00Z"}`
	for _, tc := range []struct {
		name   string
		status int
		reply  string
		call   func(*Client) (any, error)
		want   seenRequest
		check  func(t *testing.T, got any)
	}{
		{
			name: "list", status: 200,
			reply: `{"items":[` + kids + `],"items_count":1}`,
			call:  func(c *Client) (any, error) { return c.CollectionList(ctx) },
			want:  seenRequest{method: "GET", path: "/collections"},
			check: func(t *testing.T, got any) {
				r := got.(*CollectionListResponse)
				if r.Count != 1 || len(r.Items) != 1 || r.Items[0].ID != kidsID || r.Items[0].Name != "Kids" ||
					r.Items[0].CreatedAt.IsZero() {
					t.Errorf("list = %+v", r)
				}
			},
		},
		{
			name: "create new answers 201", status: 201, reply: kids,
			call: func(c *Client) (any, error) { return c.CollectionCreate(ctx, "Kids") },
			want: seenRequest{"POST", "/collections", "application/json", `{"name":"Kids"}`},
			check: func(t *testing.T, got any) {
				if col := got.(*Collection); col.ID != kidsID || col.Name != "Kids" {
					t.Errorf("collection = %+v", col)
				}
			},
		},
		{
			// The existing collection keeps its own name and items.
			name: "create existing answers 200", status: 200,
			reply: `{"id":"` + kidsID + `","name":"Kids","items_count":3,"created_at":"2026-12-13T10:00:00Z"}`,
			call:  func(c *Client) (any, error) { return c.CollectionCreate(ctx, "kids") },
			want:  seenRequest{"POST", "/collections", "application/json", `{"name":"kids"}`},
			check: func(t *testing.T, got any) {
				if col := got.(*Collection); col.ID != kidsID || col.Name != "Kids" || col.ItemsCount != 3 {
					t.Errorf("collection = %+v", col)
				}
			},
		},
		{
			name: "rename", status: 200,
			reply: `{"id":"` + kidsID + `","name":"Family","items_count":3,"created_at":"2026-12-13T10:00:00Z"}`,
			call:  func(c *Client) (any, error) { return c.CollectionRename(ctx, kidsID, "Family") },
			want:  seenRequest{"PATCH", "/collections/" + kidsID, "application/json", `{"name":"Family"}`},
			check: func(t *testing.T, got any) {
				if col := got.(*Collection); col.Name != "Family" || col.ItemsCount != 3 {
					t.Errorf("collection = %+v", col)
				}
			},
		},
		{
			name: "delete answers 204", status: 204,
			call: func(c *Client) (any, error) { return nil, c.CollectionDelete(ctx, kidsID) },
			want: seenRequest{method: "DELETE", path: "/collections/" + kidsID},
		},
		{
			name: "add", status: 200,
			reply: `{"added":1,"items_count":4,"not_in_library":["` + strings.Repeat("b", 40) + `"]}`,
			call: func(c *Client) (any, error) {
				return c.CollectionAdd(ctx, kidsID, strings.ToUpper(itemHash), strings.Repeat("b", 40))
			},
			want: seenRequest{"POST", "/collections/" + kidsID + "/items", "application/json",
				`{"resource_ids":["` + itemHash + `","` + strings.Repeat("b", 40) + `"]}`},
			check: func(t *testing.T, got any) {
				r := got.(*CollectionItemsResponse)
				if r.Added != 1 || r.ItemsCount != 4 || len(r.NotInLibrary) != 1 || r.NotInLibrary[0] != strings.Repeat("b", 40) {
					t.Errorf("add = %+v", r)
				}
			},
		},
		{
			name: "remove answers 204", status: 204,
			call: func(c *Client) (any, error) { return nil, c.CollectionRemove(ctx, kidsID, strings.ToUpper(itemHash)) },
			want: seenRequest{method: "DELETE", path: "/collections/" + kidsID + "/items/" + itemHash},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []seenRequest
			c := newTestClient(t, replying(tc.status, tc.reply, &seen), webUIAt("k"))
			got, err := tc.call(c)
			if err != nil {
				t.Fatal(err)
			}
			if len(seen) != 1 || seen[0] != tc.want {
				t.Fatalf("requests = %+v, want [%+v]", seen, tc.want)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

// Taking out an item that is not in the collection is not_found, as removing
// an absent library entry is, and a 404 is never retried.
func TestCollectionRemoveNotFound(t *testing.T) {
	var seen []seenRequest
	h := replying(404, `{"error":{"code":"not_found","message":"no such item in this collection"}}`, &seen)
	c := newTestClient(t, h, webUIAt("k"))
	err := c.CollectionRemove(context.Background(), kidsID, itemHash)
	var ae *Error
	if !IsNotFound(err) || !errors.As(err, &ae) || ae.Message != "no such item in this collection" {
		t.Errorf("err = %#v", err)
	}
	if len(seen) != 1 {
		t.Errorf("requests = %d, want 1", len(seen))
	}
}

// An id with a slash stays one path segment, escaped once: the server
// unescapes a segment once, so "../library/<hash>" reaches it as that id, and
// a twice-escaped one would reach it as "..%2Flibrary%2F<hash>".
// An id that is empty, "." or ".." never reaches the wire: behind a proxy
// that resolves dot segments, removing item ".." would delete the collection.
func TestDotAndEmptyIDsAreRefused(t *testing.T) {
	var sent []string
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Method+" "+r.URL.EscapedPath())
		w.WriteHeader(http.StatusNoContent)
	}), func(base string) (Backend, error) { return WebUI("k", WithWebUIBaseURL(base+"/v1")) })
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"remove ..":     func() error { return c.CollectionRemove(ctx, kidsID, "..") },
		"remove .":      func() error { return c.CollectionRemove(ctx, kidsID, ".") },
		"remove in ..":  func() error { return c.CollectionRemove(ctx, "..", itemHash) },
		"remove in ''":  func() error { return c.CollectionRemove(ctx, "", itemHash) },
		"add to ''":     func() error { _, err := c.CollectionAdd(ctx, "", itemHash); return err },
		"delete ..":     func() error { return c.CollectionDelete(ctx, "..") },
		"library rm ..": func() error { return c.LibraryRemove(ctx, "..") },
		"library rm ''": func() error { return c.LibraryRemove(ctx, "") },
		"delete ''":     func() error { return c.CollectionDelete(ctx, "") },
		"remove ''":     func() error { return c.CollectionRemove(ctx, kidsID, "") },
		"rename ''":     func() error { _, err := c.CollectionRename(ctx, "", "x"); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if len(sent) != 0 {
		t.Errorf("sent %v, want nothing", sent)
	}
	// A real id still goes out.
	if err := c.CollectionRemove(ctx, kidsID, itemHash); err != nil || len(sent) != 1 {
		t.Errorf("valid remove: err %v, sent %v", err, sent)
	}
}

func TestCollectionIDsArePathEscaped(t *testing.T) {
	const evil = "../library/" + itemHash
	const seg = "..%2Flibrary%2F" + itemHash
	var raw []string
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = append(raw, r.Method+" "+r.URL.EscapedPath())
		_, _ = w.Write([]byte(`{}`))
	}), func(base string) (Backend, error) { return WebUI("k", WithWebUIBaseURL(base+"/v1")) })
	ctx := context.Background()
	_, _ = c.CollectionRename(ctx, evil, "x")
	_ = c.CollectionDelete(ctx, evil)
	_, _ = c.CollectionAdd(ctx, evil, itemHash)
	_ = c.CollectionRemove(ctx, evil, itemHash)
	_ = c.CollectionRemove(ctx, kidsID, evil)
	want := []string{
		"PATCH /v1/collections/" + seg,
		"DELETE /v1/collections/" + seg,
		"POST /v1/collections/" + seg + "/items",
		"DELETE /v1/collections/" + seg + "/items/" + itemHash,
		"DELETE /v1/collections/" + kidsID + "/items/" + seg,
	}
	if strings.Join(raw, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(raw, "\n"), strings.Join(want, "\n"))
	}
}

func TestLibraryListCollection(t *testing.T) {
	var query []map[string][]string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = append(query, r.URL.Query())
		_, _ = w.Write([]byte(`{"items":[],"items_count":0,"limit":100,"offset":0,"type":"clips","sort":"recent","collection":"` + kidsID + `"}`))
	})
	c := newTestClient(t, h, webUIAt("k"))
	resp, err := c.LibraryList(context.Background(), LibraryListOptions{Type: LibraryTypeClips, Collection: kidsID})
	if err != nil {
		t.Fatal(err)
	}
	if got := query[0]["collection"]; len(got) != 1 || got[0] != kidsID {
		t.Errorf("collection = %v, want [%s]", got, kidsID)
	}
	if resp.Collection != kidsID || resp.Type != "clips" {
		t.Errorf("echo = %+v", resp)
	}
	// Not filtering sends no collection at all: a present, empty one is a
	// 404 on the server.
	if _, err := c.LibraryList(context.Background(), LibraryListOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := query[1]["collection"]; ok {
		t.Errorf("collection sent without a filter: %v", query[1])
	}
}

// A server without collections ignores collection= and answers with the
// whole library; without the echo that is not_found, not every item.
func TestLibraryListCollectionOlderServer(t *testing.T) {
	var seen []seenRequest
	h := replying(200, `{"items":[{"resource_id":"`+itemHash+`","name":"movie.mkv"}],"items_count":1,"limit":100,"offset":0,"type":"all","sort":"recent"}`, &seen)
	c := newTestClient(t, h, webUIAt("k"))
	resp, err := c.LibraryList(context.Background(), LibraryListOptions{Collection: kidsID})
	if !IsNotFound(err) || resp != nil {
		t.Errorf("resp = %+v, err = %v; want not_found", resp, err)
	}
}

func TestLibraryListUnknownCollection(t *testing.T) {
	var seen []seenRequest
	c := newTestClient(t, replying(404, `{"error":{"code":"not_found","message":"no such collection"}}`, &seen), webUIAt("k"))
	_, err := c.LibraryList(context.Background(), LibraryListOptions{Collection: kidsID})
	var ae *Error
	if !IsNotFound(err) || !errors.As(err, &ae) || ae.Message != "no such collection" {
		t.Errorf("err = %#v", err)
	}
}

func TestLibraryItemSectionFields(t *testing.T) {
	for _, tc := range []struct {
		name, item     string
		source, media  string
		collections    []string
		nilCollections bool
	}{
		{"in none: [] not nil",
			`"source":"torrent","media":"movie","collections":[]`, SourceTorrent, MediaMovie, []string{}, false},
		{"in two",
			`"source":"link","media":"clip","collections":["` + kidsID + `","x"]`, SourceLink, MediaClip, []string{kidsID, "x"}, false},
		// An unknown media decodes as sent; the caller reads it as other.
		{"unknown media kept",
			`"source":"upload","media":"audio","collections":[]`, SourceUpload, "audio", []string{}, false},
		{"older server: no fields", ``, "", "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"resource_id":"` + itemHash + `","name":"movie.mkv","size":1,"files_count":1,"added_at":"2026-12-13T10:00:00Z"`
			if tc.item != "" {
				body += "," + tc.item
			}
			var seen []seenRequest
			c := newTestClient(t, replying(200, body+"}", &seen), webUIAt("k"))
			it, err := c.LibraryGet(context.Background(), itemHash)
			if err != nil {
				t.Fatal(err)
			}
			if it.Source != tc.source || it.Media != tc.media {
				t.Errorf("source=%q media=%q", it.Source, it.Media)
			}
			if (it.Collections == nil) != tc.nilCollections || strings.Join(it.Collections, ",") != strings.Join(tc.collections, ",") {
				t.Errorf("collections = %#v", it.Collections)
			}
		})
	}
}
