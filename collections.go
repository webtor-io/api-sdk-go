package webtor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// CollectionList returns every collection of the account, by name
// regardless of case. Web-ui backend only (CapLibrary). A collection id that
// is not one of the account's collections, someone else's included, is a
// not_found error in every Collection* method and in LibraryList.
func (c *Client) CollectionList(ctx context.Context) (*CollectionListResponse, error) {
	if err := c.require(CapLibrary); err != nil {
		return nil, err
	}
	var out CollectionListResponse
	if err := c.do(ctx, apiRequest{method: http.MethodGet, path: "collections"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CollectionCreate creates a collection. Idempotent by name: when one of the
// account's collections already has the name, in any case, it returns that
// collection unchanged (its own name, its items). The server tells the two
// apart (201 new, 200 existing); the SDK does not, as with LibraryAdd. A
// new collection past the limit of 100 is a conflict error.
//
// A name is 1–64 characters once surrounding spaces are trimmed, with no
// "/", "\", control characters, leading dot, or trailing dot or space; a
// refused name is a bad_request error whose Message says which rule.
func (c *Client) CollectionCreate(ctx context.Context, name string) (*Collection, error) {
	if err := c.require(CapLibrary); err != nil {
		return nil, err
	}
	return c.collectionWrite(ctx, http.MethodPost, "collections", name)
}

// CollectionRename renames a collection, by CollectionCreate's name rules; a
// change of case alone renames too. The items stay. Another collection's
// name, in any case, is a conflict error.
func (c *Client) CollectionRename(ctx context.Context, id, name string) (*Collection, error) {
	if err := c.require(CapLibrary); err != nil {
		return nil, err
	}
	return c.collectionWrite(ctx, http.MethodPatch, "collections/"+url.PathEscape(id), name)
}

func (c *Client) collectionWrite(ctx context.Context, method, path, name string) (*Collection, error) {
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		return nil, err
	}
	var out Collection
	err = c.do(ctx, apiRequest{method: method, path: path, body: body, contentType: "application/json"}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CollectionDelete deletes a collection and nothing else: its items stay in
// the library and in the account's other collections.
func (c *Client) CollectionDelete(ctx context.Context, id string) error {
	if err := c.require(CapLibrary); err != nil {
		return err
	}
	return c.do(ctx, apiRequest{method: http.MethodDelete, path: "collections/" + url.PathEscape(id)}, nil)
}

// CollectionAdd puts library items into a collection: 1 to 1000 ids per
// call, more or none is a bad_request error. Idempotent: an item already in
// the collection is left as it is and not counted in Added. Ids that are not
// in the library are not added and come back in NotInLibrary.
func (c *Client) CollectionAdd(ctx context.Context, id string, resourceIDs ...string) (*CollectionItemsResponse, error) {
	if err := c.require(CapLibrary); err != nil {
		return nil, err
	}
	ids := make([]string, len(resourceIDs))
	for i, rid := range resourceIDs {
		ids[i] = normalizeResourceID(rid)
	}
	body, err := json.Marshal(map[string][]string{"resource_ids": ids})
	if err != nil {
		return nil, err
	}
	var out CollectionItemsResponse
	err = c.do(ctx, apiRequest{
		method:      http.MethodPost,
		path:        "collections/" + url.PathEscape(id) + "/items",
		body:        body,
		contentType: "application/json",
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CollectionRemove takes an item out of a collection only: it stays in the
// library and in the account's other collections. Not idempotent, as
// LibraryRemove: an item that is not in the collection is a not_found error.
func (c *Client) CollectionRemove(ctx context.Context, id, resourceID string) error {
	if err := c.require(CapLibrary); err != nil {
		return err
	}
	return c.do(ctx, apiRequest{
		method: http.MethodDelete,
		path:   "collections/" + url.PathEscape(id) + "/items/" + url.PathEscape(normalizeResourceID(resourceID)),
	}, nil)
}
