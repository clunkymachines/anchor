package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"anchor/internal/domain"
)

func TestInvitationSignupAppliesThePasswordRules(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	inviter := testMember(t, store, organisationID, "admin@example.com")
	invite, err := store.InviteUserToOrganisation(ctx, organisationID, inviter.ID, "new@example.com", time.Now())
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	server := testServerWithTemplates(t, store)
	signUp := func(password string) *httptest.ResponseRecorder {
		req := formRequest(http.MethodPost, "/invitations/"+invite.Token, url.Values{"name": {"New User"}, "password": {password}}, domain.User{})
		req.SetPathValue("token", invite.Token)
		res := httptest.NewRecorder()
		server.invitationSignupPost(res, req)
		return res
	}

	for password, want := range map[string]string{
		"short":                 "Password must be at least 8 characters.",
		strings.Repeat("a", 73): "Password must be at most 72 bytes.",
		strings.Repeat("é", 40): "Password must be at most 72 bytes.",
	} {
		res := signUp(password)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("password %q: expected %q, got %d", password, want, res.Code)
		}
	}
	if res := signUp("long-enough"); res.Code != http.StatusSeeOther {
		t.Fatalf("valid password refused: %d", res.Code)
	}
}
