package signin

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/store"
)

const (
	pinTries = 4
	pinDelay = time.Second
	// proofTime is how long Plex accepts a signed statement.
	proofTime = 5 * time.Minute
	// signOutTimeout is how long signing out waits for Plex.
	signOutTimeout = 10 * time.Second
)

// errNotOwner means that someone surely owns none of the servers, but that it
// isn't known what they can open.
var errNotOwner = errors.New("not the owner of a Plex server")

// plexHeader returns the headers of an app with the ID. An ID can only go through
// Plex's page once, so every browser has its own and renews its sign-in after that.
func plexHeader(id string) http.Header {
	return http.Header{"X-Plex-Product": {"Leavarr"}, "X-Plex-Client-Identifier": {id}}
}

// plexKey returns the key pair of one sign-in. Plex refuses a key that another
// device already uses, so every sign-in has its own.
func plexKey(seed []byte) (private, public jose.JSONWebKey) {
	key := ed25519.NewKeyFromSeed(seed)
	id := hex.EncodeToString(hash(string(key.Public().(ed25519.PublicKey))))
	private = jose.JSONWebKey{Key: key, KeyID: id, Algorithm: string(jose.EdDSA), Use: "sig"}
	return private, private.Public()
}

// plexProof signs a statement that proves who started the sign-in.
func (s *Service) plexProof(ctx context.Context, header http.Header, seed []byte) (string, error) {
	var nonce struct {
		Nonce string `json:"nonce"`
	}
	if err := s.call(ctx, http.MethodGet, s.plexTV+"/api/v2/auth/nonce", header, nil, &nonce); err != nil {
		return "", err
	}
	key, _ := plexKey(seed)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", err
	}
	now := time.Now()
	return jwt.Signed(signer).Claims(map[string]any{
		"aud": "plex.tv", "iss": header.Get("X-Plex-Client-Identifier"), "nonce": nonce.Nonce,
		"scope": "username,friendly_name", "iat": now.Unix(), "exp": now.Add(proofTime).Unix(),
	}).Serialize()
}

func (s *Service) startPlex(ctx context.Context) (string, attempt, error) {
	id := rand.Text()
	header := plexHeader(id)
	seed := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(seed)
	_, public := plexKey(seed)
	var pin struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := s.call(ctx, http.MethodPost, s.plexTV+"/api/v2/pins", header, map[string]any{"jwk": public, "strong": true}, &pin); err != nil {
		return "", attempt{}, err
	}
	query := url.Values{
		"clientID": {id}, "code": {pin.Code},
		"context[device][product]": {"Leavarr"}, "forwardUrl": {s.url + "/api/sign-in/plex/callback"},
	}
	return "https://app.plex.tv/auth#?" + query.Encode(), attempt{Method: "plex", PIN: pin.ID, PlexID: id, PlexKey: seed}, nil
}

func (s *Service) finishPlex(r *http.Request, started attempt) (store.Session, error) {
	ctx := r.Context()
	if len(started.PlexKey) != ed25519.SeedSize || started.PlexID == "" {
		return store.Session{}, errExpired
	}
	header := plexHeader(started.PlexID)
	proof, err := s.plexProof(ctx, header, started.PlexKey)
	if err != nil {
		return store.Session{}, err
	}
	address := fmt.Sprintf("%s/api/v2/pins/%d?deviceJWT=%s", s.plexTV, started.PIN, proof)
	var pin struct {
		Token string `json:"authToken"`
	}
	for try := 1; ; try++ {
		if err := s.call(ctx, http.MethodGet, address, header, nil, &pin); err != nil {
			return store.Session{}, err
		}
		if pin.Token != "" {
			break
		}
		if try == pinTries {
			return store.Session{}, errUnapproved
		}
		select {
		case <-ctx.Done():
			return store.Session{}, ctx.Err()
		case <-time.After(pinDelay):
		}
	}
	header.Set("X-Plex-Token", pin.Token)
	user, err := s.plexUser(ctx, header, false, nil)
	if err != nil {
		s.signOutPlex(ctx, header)
		return store.Session{}, err
	}
	return store.Session{User: user, PlexID: started.PlexID, PlexKey: started.PlexKey}, nil
}

// plexToken gets a new token for a browser that signed in before.
func (s *Service) plexToken(ctx context.Context, session store.Session) (http.Header, error) {
	if len(session.PlexKey) != ed25519.SeedSize {
		return nil, errUnapproved
	}
	header := plexHeader(session.PlexID)
	proof, err := s.plexProof(ctx, header, session.PlexKey)
	if err != nil {
		return nil, err
	}
	var result struct {
		Token string `json:"auth_token"`
	}
	err = s.call(ctx, http.MethodPost, s.plexTV+"/api/v2/auth/token", header, map[string]string{"jwt": proof}, &result)
	if status, ok := errors.AsType[statusError](err); ok && status.code < 500 && status.code != http.StatusTooManyRequests {
		slog.Warn("Plex refused to renew a sign-in", "error", err)
		return nil, errUnapproved
	}
	if err == nil && result.Token == "" {
		err = errors.New("plex.tv: unexpected response")
	}
	if err != nil {
		return nil, err
	}
	header.Set("X-Plex-Token", result.Token)
	return header, nil
}

// renewPlex checks again who someone is and what they can access.
func (s *Service) renewPlex(ctx context.Context, session store.Session) (store.User, error) {
	header, err := s.plexToken(ctx, session)
	if err != nil {
		return store.User{}, err
	}
	user, err := s.plexUser(ctx, header, true, session.Libraries)
	if err == nil && user.Account != session.Account {
		err = errDenied
	}
	if session.Admin && errors.Is(err, errNotOwner) {
		// They have to sign in again to get what is left.
		slog.Warn("can't see what someone who isn't the owner anymore can open", "account", session.Account, "error", err)
		err = errDenied
	}
	if errors.Is(err, errDenied) {
		s.signOutPlex(ctx, header)
	}
	return user, err
}

func (s *Service) endPlex(ctx context.Context, session store.Session) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signOutTimeout)
	defer cancel()
	header, err := s.plexToken(ctx, session)
	if err != nil {
		slog.Warn("can't end a Plex session", "error", err)
		return
	}
	s.signOutPlex(ctx, header)
}

func (s *Service) signOutPlex(ctx context.Context, header http.Header) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signOutTimeout)
	defer cancel()
	if err := s.call(ctx, http.MethodDelete, s.plexTV+"/api/v2/users/signout", header, nil, nil); err != nil {
		slog.Warn("can't end a Plex session", "error", err)
	}
}

// plexUser returns who the token in the headers belongs to, if they have access
// to a server. If the owner of a server can't be checked, strict makes that an
// error. Otherwise nobody becomes an admin. Someone keeps the known libraries of
// a server that can't be reached.
func (s *Service) plexUser(ctx context.Context, header http.Header, strict bool, known []string) (store.User, error) {
	account, err := s.plexAccount(ctx, header)
	if err != nil {
		return store.User{}, refused(err)
	}
	var resources []struct {
		ID    string `json:"clientIdentifier"`
		Owned bool   `json:"owned"`
		Token string `json:"accessToken"`
	}
	if err := s.call(ctx, http.MethodGet, s.plexTV+"/api/v2/resources", header, nil, &resources); err != nil {
		return store.User{}, refused(err)
	}
	access, owned := map[string][]string{}, map[string]bool{}
	for _, resource := range resources {
		access[resource.ID] = append(access[resource.ID], resource.Token)
		owned[resource.ID] = owned[resource.ID] || resource.Owned
	}
	user := store.User{Account: fmt.Sprintf("plex:%d", account.ID), Name: cmp.Or(account.Title, account.Username, "Plex user")}
	// reached is false if a server couldn't say who it is, so its owner isn't known.
	allowed, reached := false, true
	var failed error
	keep := func(server config.NamedConnection) {
		for _, library := range known {
			if strings.HasPrefix(library, server.FullName()+"/") {
				user.Libraries = append(user.Libraries, library)
			}
		}
	}
	for _, server := range s.plex {
		var identity struct {
			MediaContainer struct {
				ID string `json:"machineIdentifier"`
			}
		}
		if err := s.call(ctx, http.MethodGet, strings.TrimRight(server.URL, "/")+"/identity", http.Header{}, nil, &identity); err != nil {
			failed, reached = err, false
			keep(server)
			continue
		}
		id := identity.MediaContainer.ID
		if id == "" || access[id] == nil {
			continue
		}
		if owned[id] {
			user.Admin, err = s.ownsPlex(ctx, header, server, account.ID)
			if err != nil {
				slog.Warn("can't check who owns the Plex server", "server", server.FullName(), "error", err)
				if strict {
					return store.User{}, err
				}
			}
			if user.Admin {
				user.Libraries = nil
				return user, nil
			}
		}
		libraries, err := s.plexLibraries(ctx, header, server, access[id])
		switch {
		case errors.Is(err, errDenied):
		case err != nil:
			failed = err
			keep(server)
		default:
			allowed = true
			user.Libraries = append(user.Libraries, libraries...)
		}
	}
	switch {
	case allowed:
		return user, nil
	case failed != nil && reached && strict:
		return store.User{}, fmt.Errorf("%w: %w", errNotOwner, failed)
	}
	return store.User{}, cmp.Or(failed, errDenied)
}

// refused returns errUnapproved if Plex doesn't accept the token of someone.
func refused(err error) error {
	if status, ok := errors.AsType[statusError](err); ok && (status.code == http.StatusUnauthorized || status.code == http.StatusForbidden) {
		return fmt.Errorf("%w: %w", errUnapproved, err)
	}
	return err
}

// plexLibraries asks the server which libraries someone can open. That also
// proves their access, because the ID of a server is public and devices choose
// their own.
func (s *Service) plexLibraries(ctx context.Context, header http.Header, server config.NamedConnection, tokens []string) ([]string, error) {
	header = header.Clone()
	for _, token := range tokens {
		if token == "" {
			continue
		}
		header.Set("X-Plex-Token", token)
		var sections struct {
			MediaContainer struct {
				Directory []struct {
					Key string `json:"key"`
				}
			}
		}
		err := s.call(ctx, http.MethodGet, strings.TrimRight(server.URL, "/")+"/library/sections", header, nil, &sections)
		if status, ok := errors.AsType[statusError](err); ok && (status.code == http.StatusUnauthorized || status.code == http.StatusForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		libraries := []string{}
		for _, section := range sections.MediaContainer.Directory {
			libraries = append(libraries, server.FullName()+"/"+section.Key)
		}
		return libraries, nil
	}
	return nil, errDenied
}

type plexAccount struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Username string `json:"username"`
}

func (s *Service) plexAccount(ctx context.Context, header http.Header) (plexAccount, error) {
	var account plexAccount
	if err := s.call(ctx, http.MethodGet, s.plexTV+"/api/v2/user", header, nil, &account); err != nil {
		return plexAccount{}, err
	}
	if account.ID <= 0 {
		return plexAccount{}, fmt.Errorf("plex.tv: the account has no ID")
	}
	return account, nil
}

// ownsPlex reports whether the API key of the server belongs to the account.
// Plex's list of owned devices isn't enough to make someone an admin, because
// devices choose their own ID and the ID of a server is public.
func (s *Service) ownsPlex(ctx context.Context, header http.Header, server config.NamedConnection, account int64) (bool, error) {
	key, err := server.APIKey.Read()
	if err != nil {
		return false, err
	}
	header = header.Clone()
	header.Set("X-Plex-Token", key)
	owner, err := s.plexAccount(ctx, header)
	return err == nil && owner.ID == account, err
}
