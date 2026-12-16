package rizamo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientReads(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer rz_live_test" {
			t.Fatalf("Authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/inbox/threads":
			if r.Method != http.MethodGet {
				t.Fatalf("method = %s", r.Method)
			}
			q := r.URL.Query()
			if q.Get("profileId") != "prof_1" || q.Get("kind") != "review" || q.Get("limit") != "50" || q.Get("cursor") != "c1" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"id":            "thr_1",
					"profileId":     "prof_1",
					"accountId":     "acc_1",
					"network":       "google",
					"kind":          "review",
					"review":        map[string]any{"rating": 5, "media": []map[string]any{{"type": "photo", "url": "https://img.example/1.jpg"}}, "reply": map[string]any{"state": "pending", "issue": nil}},
					"contact":       map[string]any{"name": "Ana", "handle": "", "initials": "AN", "color": "#111", "avatarUrl": nil},
					"postId":        nil,
					"networkPostId": nil,
					"preview":       "Great",
					"lastMessageAt": "2026-11-06T09:00:00Z",
					"unread":        true,
					"status":        "open",
					"assignee":      nil,
					"sentiment":     "positive",
				}},
				"nextCursor": "c2",
			})
		case "/inbox/threads/thr_1":
			if r.Method != http.MethodGet {
				t.Fatalf("method = %s", r.Method)
			}
			q := r.URL.Query()
			if q.Get("limit") != "20" || q.Get("before") != "msg_9" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"thread": map[string]any{"id": "thr_1", "accountId": "acc_1", "network": "instagram", "kind": "comment"},
				"messages": []map[string]any{{
					"id":          "msg_1",
					"threadId":    "thr_1",
					"direction":   "inbound",
					"text":        "Hi",
					"attachments": []map[string]any{{"type": "image", "url": "https://cdn.example/a.jpg", "previewUrl": nil}},
					"at":          "2026-11-06T09:00:00Z",
					"author":      map[string]any{"name": "Bob", "handle": "@bob", "initials": "BO", "color": "#222", "avatarUrl": nil},
					"hidden":      false,
					"liked":       true,
					"first":       true,
				}},
				"nextCursor": "msg_0",
			})
		case "/inbox/posts":
			if r.URL.Query().Get("profileId") != "prof_1" || r.URL.Query().Get("cursor") != "p1" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"post": map[string]any{
						"id": "npost_1", "profileId": "prof_1", "accountId": "acc_1", "network": "instagram",
						"networkId": "123", "origin": "external", "postId": nil, "format": "feed",
						"caption": "Cap", "url": "https://ig.example/p/1", "thumbnailUrl": "https://cdn.example/t.jpg",
						"publishedAt": "2026-11-01T00:00:00Z",
					},
					"threads": 3, "open": 1, "unread": 1, "lastMessageAt": "2026-11-06T09:00:00Z",
				}},
				"nextCursor": "p2",
			})
		case "/network-posts/npost_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "npost_1", "accountId": "acc_1", "network": "instagram", "caption": "Cap",
			})
		case "/events":
			q := r.URL.Query()
			if q.Get("type") != "comment.received" || q.Get("since") != "2026-11-01T00:00:00Z" ||
				q.Get("until") != "2026-11-02T00:00:00Z" || q.Get("cursor") != "e1" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"id": "ev_1", "type": "comment.received", "at": "2026-11-01T12:00:00Z",
					"summary":  "New comment",
					"resource": map[string]any{"type": "thread", "id": "thr_1"},
					"data":     map[string]any{"threadId": "thr_1"},
				}},
				"nextCursor": "",
			})
		case "/accounts/acc_1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "acc_1", "network": "instagram", "login": "facebook",
				"connectionId": "conn_1", "reconnectBy": nil, "messagesOff": true, "capabilities": []string{"comments"}})
		case "/connect/facebook":
			q := r.URL.Query()
			if q.Get("connectionId") != "conn_1" || q.Get("redirectUrl") != "https://k.test/back" || q.Has("profileId") {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://app.rizamo.test/r", "expiresAt": "2026-12-01T00:00:00Z", "profile": nil})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "rz_live_test")

	acc, err := c.Account(ctx, "acc_1")
	if err != nil || acc.Login != "facebook" || acc.ConnectionID != "conn_1" || acc.ReconnectBy != "" || !acc.MessagesOff {
		t.Fatalf("account: %+v %v", acc, err)
	}
	if link, err := c.ReconnectLink(ctx, acc.Login, acc.ConnectionID, "https://k.test/back"); err != nil || link.URL != "https://app.rizamo.test/r" {
		t.Fatalf("reconnect: %+v %v", link, err)
	}

	threads, next, err := c.ListThreads(ctx, ThreadListOptions{ProfileID: "prof_1", Kind: "review", Limit: 50, Cursor: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if next != "c2" || len(threads) != 1 || threads[0].Review == nil || *threads[0].Review.Rating != 5 || threads[0].Review.Reply.State != "pending" {
		t.Fatalf("unexpected threads: %+v next=%q", threads, next)
	}

	detail, err := c.GetThread(ctx, "thr_1", 20, "msg_9")
	if err != nil {
		t.Fatal(err)
	}
	if detail.NextCursor != "msg_0" || len(detail.Messages) != 1 || detail.Messages[0].Liked == nil || !*detail.Messages[0].Liked || !detail.Messages[0].First {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	posts, pNext, err := c.ListInboxPosts(ctx, "prof_1", 10, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if pNext != "p2" || len(posts) != 1 || posts[0].Post.ID != "npost_1" || posts[0].Open != 1 {
		t.Fatalf("unexpected inbox posts: %+v next=%q", posts, pNext)
	}

	np, err := c.GetNetworkPost(ctx, "npost_1")
	if err != nil {
		t.Fatal(err)
	}
	if np.ID != "npost_1" || np.Caption != "Cap" {
		t.Fatalf("unexpected network post: %+v", np)
	}

	events, eNext, err := c.ListEvents(ctx, EventListOptions{
		Type:   "comment.received",
		Since:  "2026-11-01T00:00:00Z",
		Until:  "2026-11-02T00:00:00Z",
		Cursor: "e1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if eNext != "" || len(events) != 1 || events[0].Resource.ID != "thr_1" {
		t.Fatalf("unexpected events: %+v next=%q", events, eNext)
	}
}

func TestClientWritesAndErrors(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/inbox/threads/thr_1/messages":
			if r.Header.Get("Idempotency-Key") != "idem-1" {
				t.Fatalf("Idempotency-Key = %q", r.Header.Get("Idempotency-Key"))
			}
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["text"] != "hello" || body["retryOf"] != "msg_fail" {
				t.Fatalf("unexpected body: %+v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_2", "delivery": "sending"})
		case r.Method == http.MethodPatch && r.URL.Path == "/inbox/threads/thr_1/messages/msg_1":
			var body map[string]bool
			_ = json.NewDecoder(r.Body).Decode(&body)
			if !body["hidden"] {
				t.Fatalf("unexpected body: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "hidden": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/inbox/threads/thr_1/messages/msg_1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "threadDeleted": true})
		case r.Method == http.MethodPost && r.URL.Path == "/inbox/threads/thr_1/messages/msg_1/like":
			if r.Header.Get("Idempotency-Key") != "idem-2" {
				t.Fatalf("Idempotency-Key = %q", r.Header.Get("Idempotency-Key"))
			}
			var body map[string]bool
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["liked"] {
				t.Fatalf("unexpected body: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "liked": false})
		case r.Method == http.MethodPost && r.URL.Path == "/inbox/threads/thr_1/private-reply":
			if r.Header.Get("Idempotency-Key") != "idem-3" {
				t.Fatalf("Idempotency-Key = %q", r.Header.Get("Idempotency-Key"))
			}
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body) != 1 || body["text"] != "in private" {
				t.Fatalf("unexpected body: %+v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_3", "threadId": "thr_dm", "at": "2026-11-06T10:21:00Z"})
		case r.URL.Path == "/inbox/threads/thr_429/messages":
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "rate_limited", "message": "slow down"}})
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "rz_live_test")

	msg, err := c.ReplyWithOptions(ctx, "thr_1", "hello", "msg_fail", "idem-1")
	if err != nil || msg.ID != "msg_2" || msg.Delivery != "sending" {
		t.Fatalf("reply = %+v, err = %v", msg, err)
	}

	hidden, err := c.SetMessageHidden(ctx, "thr_1", "msg_1", true)
	if err != nil || !hidden.Hidden {
		t.Fatalf("hide = %+v, err = %v", hidden, err)
	}

	del, err := c.DeleteMessage(ctx, "thr_1", "msg_1")
	if err != nil || del.ID != "msg_1" || !del.ThreadDeleted {
		t.Fatalf("delete = %+v, err = %v", del, err)
	}

	unliked, err := c.SetMessageLiked(ctx, "thr_1", "msg_1", false, "idem-2")
	if err != nil || unliked.Liked == nil || *unliked.Liked {
		t.Fatalf("unlike = %+v, err = %v", unliked, err)
	}

	private, err := c.PrivateReply(ctx, "thr_1", "in private", "idem-3")
	if err != nil || private.ID != "msg_3" || private.ThreadID != "thr_dm" || private.At != "2026-11-06T10:21:00Z" {
		t.Fatalf("private reply = %+v, err = %v", private, err)
	}

	_, err = c.Reply(ctx, "thr_429", "hi")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 429 || ae.Code != "rate_limited" || ae.RetryAfter != 12*time.Second {
		t.Fatalf("expected 429 APIError with RetryAfter=12s, got %v", err)
	}
}

func TestThreadMentionAndPrivateReply(t *testing.T) {
	var threads []Thread
	raw := `[{"kind":"mention","mention":{"in":"comment","url":"https://ig.example/p/2"},"privateReply":null},
		{"kind":"mention","mention":{"in":"caption","url":null}},
		{"kind":"comment","mention":null,"privateReply":{"at":"2026-11-06T10:21:00Z","threadId":"thr_dm"}},
		{"kind":"comment","privateReply":{"at":"2026-11-06T10:21:00Z","threadId":null}}]`
	if err := json.Unmarshal([]byte(raw), &threads); err != nil {
		t.Fatal(err)
	}
	if *threads[0].Mention != (ThreadMention{In: "comment", URL: "https://ig.example/p/2"}) || threads[0].PrivateReply != nil ||
		*threads[1].Mention != (ThreadMention{In: "caption"}) || threads[2].Mention != nil ||
		*threads[2].PrivateReply != (ThreadPrivateReply{At: "2026-11-06T10:21:00Z", ThreadID: "thr_dm"}) || threads[3].PrivateReply.ThreadID != "" {
		t.Fatalf("threads: %+v", threads)
	}
}
