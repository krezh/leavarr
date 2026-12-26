package fake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// DiscordToken is what a Discord sign-in gives.
const DiscordToken = "discord-token"

// Refuse makes Discord not deliver private messages.
func (s *Services) Refuse(refused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused = refused
}

// getDiscord answers what a browser or a sign-in asks. Everyone is the same
// person there.
func (s *Services) getDiscord(w http.ResponseWriter, r *http.Request, path string) bool {
	switch path {
	case "/oauth2/authorize":
		query := r.URL.Query()
		back := url.Values{"code": {"discord-code"}, "state": {query.Get("state")}}
		http.Redirect(w, r, query.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	case "/api/v10/users/@me":
		if r.Header.Get("Authorization") != "Bearer "+DiscordToken || !strings.HasPrefix(r.UserAgent(), "DiscordBot (") {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		_, _ = io.WriteString(w, `{"id":"900","username":"alex_w","global_name":"Alex"}`)
	default:
		return false
	}
	return true
}

// changeDiscord handles sign-ins and what the bot does.
func (s *Services) changeDiscord(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
	if !strings.HasPrefix(path, "/api/") {
		return false
	}
	if !strings.HasPrefix(r.UserAgent(), "DiscordBot (") {
		w.WriteHeader(http.StatusForbidden)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/api/oauth2/token") {
		form, _ := url.ParseQuery(string(body))
		if _, secret, _ := r.BasicAuth(); secret != Key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
			return true
		}
		if path == "/api/oauth2/token/revoke" {
			s.changes = append(s.changes, "discord revoke "+form.Get("token"))
			return true
		}
		if form.Get("code") != "discord-code" || form.Get("code_verifier") == "" || form.Get("grant_type") != "authorization_code" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return true
		}
		_, _ = io.WriteString(w, `{"access_token":"`+DiscordToken+`","token_type":"Bearer","expires_in":604800,"scope":"identify"}`)
		return true
	}
	if r.Header.Get("Authorization") != "Bot "+Key {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	var message struct {
		Recipient string `json:"recipient_id"`
		Content   string `json:"content"`
	}
	_ = json.Unmarshal(body, &message)
	to, found := strings.CutPrefix(path, "/api/v10/channels/dm-")
	to, isMessage := strings.CutSuffix(to, "/messages")
	switch {
	case path == "/api/v10/users/@me/channels" && message.Recipient != "":
		_, _ = fmt.Fprintf(w, `{"id":"dm-%s"}`, message.Recipient)
	case !found || !isMessage || message.Content == "":
		w.WriteHeader(http.StatusBadRequest)
	case s.refused:
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Cannot send messages to this user","code":50007}`)
	default:
		s.changes = append(s.changes, "message to "+to+": "+message.Content)
		_, _ = io.WriteString(w, `{"id":"1"}`)
	}
	return true
}
