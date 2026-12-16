package oidc

import (
	"encoding/json"

	"github.com/rezible/rezible/ent/user"
)

func (s *UserAuthSuite) TestMakeSessionReadsOrganizationClaims() {
	claims := func(accessClaims string) *VerifiedProviderAuthClaims {
		vc := &VerifiedProviderAuthClaims{IdentityClaims: ProviderIdentityTokenClaims{Sub: "user-1"}}
		s.Require().NoError(json.Unmarshal([]byte(accessClaims), &vc.AccessClaims))
		return vc
	}

	sess, sessErr := claims(`{"org_id":"org-1","org_name":"Acme","org_role":"admin","org_slug":"acme"}`).makeSession(true)
	s.Require().NoError(sessErr)
	s.Equal("org-1", sess.Org.AuthProviderID)
	s.Equal("Acme", sess.Org.Name)
	s.Equal(user.RoleAdmin, sess.Role)
	s.Equal("user-1", sess.User.AuthProviderID)

	for name, accessClaims := range map[string]string{
		"missing org_id":   `{"org_name":"Acme","org_role":"member"}`,
		"missing org_role": `{"org_id":"org-1","org_name":"Acme"}`,
		"unknown org_role": `{"org_id":"org-1","org_name":"Acme","org_role":"owner"}`,
	} {
		s.Run(name, func() {
			_, refusedErr := claims(accessClaims).makeSession(true)
			s.Error(refusedErr)
		})
	}

	single, singleErr := claims(`{}`).makeSession(false)
	s.Require().NoError(singleErr)
	s.Empty(single.Role)
}
