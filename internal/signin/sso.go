package signin

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/store"
)

// sso returns the provider and how to talk to it. The provider is only looked
// up when someone signs in, so Leavarr can start without it.
func (s *Service) sso(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	secret, err := s.settings.SSO.ClientSecret.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("sso: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provider == nil {
		provider, err := oidc.NewProvider(ctx, s.settings.SSO.Issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("sso: %w", err)
		}
		s.provider = provider
	}
	var supported struct {
		Scopes []string `json:"scopes_supported"`
	}
	if err := s.provider.Claims(&supported); err != nil {
		return nil, nil, fmt.Errorf("sso: %w", err)
	}
	scopes := []string{oidc.ScopeOpenID, "profile"}
	if slices.Contains(supported.Scopes, "groups") {
		scopes = append(scopes, "groups")
	}
	return s.provider, &oauth2.Config{
		ClientID: s.settings.SSO.ClientID, ClientSecret: secret, Endpoint: s.provider.Endpoint(),
		RedirectURL: s.url + "/api/sign-in/sso/callback", Scopes: scopes,
	}, nil
}

func (s *Service) startSSO(ctx context.Context) (string, attempt, error) {
	_, client, err := s.sso(oidc.ClientContext(ctx, s.http))
	if err != nil {
		return "", attempt{}, err
	}
	started := attempt{Method: "sso", State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier()}
	return client.AuthCodeURL(started.State, oidc.Nonce(started.Nonce), oauth2.S256ChallengeOption(started.Verifier)), started, nil
}

func (s *Service) finishSSO(r *http.Request, started attempt) (store.Session, error) {
	user, err := s.checkSSO(r, started)
	return store.Session{User: user, Policy: Policy(s.settings)}, err
}

// Policy identifies the settings that decide who is an admin.
func Policy(settings config.SignIn) string {
	sso := settings.SSO
	return hex.EncodeToString(hash(fmt.Sprintf("%q %q %q %q", sso.Issuer, sso.ClientID, sso.GroupsClaim, sso.AdminGroup)))
}

// outdated reports whether the settings that made someone an admin have
// changed.
func (s *Service) outdated(session store.Session) bool {
	return strings.HasPrefix(session.Account, "sso:") && session.Policy != Policy(s.settings)
}

func (s *Service) checkSSO(r *http.Request, started attempt) (store.User, error) {
	query := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(started.State)) != 1 {
		return store.User{}, errExpired
	}
	switch query.Get("error") {
	case "":
	case "access_denied":
		return store.User{}, errDenied
	default:
		return store.User{}, fmt.Errorf("sso: the provider answered with the error %q", query.Get("error"))
	}

	ctx := oidc.ClientContext(r.Context(), s.http)
	provider, client, err := s.sso(ctx)
	if err != nil {
		return store.User{}, err
	}
	token, err := client.Exchange(ctx, query.Get("code"), oauth2.VerifierOption(started.Verifier))
	if err != nil {
		// The text of this error can contain the provider's whole response.
		if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
			return store.User{}, fmt.Errorf("sso: the provider refused the code: %q", cmp.Or(refused.ErrorCode, "unknown error"))
		}
		return store.User{}, fmt.Errorf("sso: %w", err)
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: s.settings.SSO.ClientID}).Verify(ctx, raw)
	if err != nil {
		return store.User{}, fmt.Errorf("sso: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(started.Nonce)) != 1 {
		return store.User{}, errExpired
	}

	claims := map[string]any{}
	if err := id.Claims(&claims); err != nil {
		return store.User{}, fmt.Errorf("sso: %w", err)
	}
	if _, ok := claims[s.settings.SSO.GroupsClaim]; !ok && provider.UserInfoEndpoint() != "" {
		info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil {
			return store.User{}, fmt.Errorf("sso: %w", err)
		}
		if info.Subject != id.Subject {
			return store.User{}, errors.New("sso: the user info is about someone else")
		}
		if err := info.Claims(&claims); err != nil {
			return store.User{}, fmt.Errorf("sso: %w", err)
		}
	}
	if !inGroup(claims[s.settings.SSO.GroupsClaim], s.settings.SSO.AdminGroup) {
		return store.User{}, errDenied
	}
	claim := func(name string) string { text, _ := claims[name].(string); return text }
	name := cmp.Or(claim("name"), claim("preferred_username"), claim("email"), "Admin")
	return store.User{Account: "sso:" + id.Subject, Name: name, Admin: true}, nil
}

// inGroup reports whether a claim, which is a list or a single name, has the
// group.
func inGroup(claim any, group string) bool {
	if list, ok := claim.([]any); ok {
		return slices.Contains(list, any(group))
	}
	return claim == any(group)
}
