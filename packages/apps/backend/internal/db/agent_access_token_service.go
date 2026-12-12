package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	aat "github.com/rezible/rezible/ent/agentaccesstoken"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

// agentAccessSecretPrefix starts every agent access token secret, so a leaked one is recognizable.
const agentAccessSecretPrefix = "rez_at_"

// agentAccessSecret is an agent access token's secret.
type agentAccessSecret string

func newAgentAccessSecret() (agentAccessSecret, error) {
	random := make([]byte, 32)
	if _, readErr := rand.Read(random); readErr != nil {
		return "", fmt.Errorf("generate secret: %w", readErr)
	}
	return agentAccessSecret(agentAccessSecretPrefix + base64.RawURLEncoding.EncodeToString(random)), nil
}

// hash is what is stored of the secret. The secret is random, so an unsalted hash cannot be reversed.
func (s agentAccessSecret) hash() string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s agentAccessSecret) wellFormed() bool {
	return strings.HasPrefix(string(s), agentAccessSecretPrefix) && len(s) > len(agentAccessSecretPrefix)
}

// maxAgentAccessTokenLifetime is the longest an agent access token can last.
const maxAgentAccessTokenLifetime = 365 * 24 * time.Hour

type AgentAccessTokenService struct {
	db    rez.Database
	clock rez.Clock
}

func NewAgentAccessTokenService(db rez.Database, clock rez.Clock) (*AgentAccessTokenService, error) {
	return &AgentAccessTokenService{db: db, clock: clock}, nil
}

// tokenUser is the context's user, who must have authenticated with a session: no token can manage tokens.
func (s *AgentAccessTokenService) tokenUser(ctx context.Context) (uuid.UUID, error) {
	ec := execution.GetContext(ctx)
	userID, isUser := ec.UserID()
	if !isUser {
		return uuid.Nil, errs.ErrForbidden
	}
	if _, viaToken := ec.Token(); viaToken {
		return uuid.Nil, errs.ErrForbidden
	}
	return userID, nil
}

func (s *AgentAccessTokenService) CreateAgentAccessToken(ctx context.Context, params rez.CreateAgentAccessTokenParams) (*rez.CreatedAgentAccessToken, error) {
	userID, userErr := s.tokenUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, errs.New(errs.CodeInvalidInput, "a token needs a name")
	}
	now := s.clock.Now()
	if !params.ExpiresAt.After(now) || params.ExpiresAt.Sub(now) > maxAgentAccessTokenLifetime {
		return nil, errs.New(errs.CodeInvalidInput, "a token must expire within a year")
	}
	secret, secretErr := newAgentAccessSecret()
	if secretErr != nil {
		return nil, secretErr
	}
	create := s.db.Client(ctx).AgentAccessToken.Create().
		SetUserID(userID).
		SetName(name).
		SetTokenHash(secret.hash()).
		SetExpiresAt(params.ExpiresAt).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	token, createErr := create.Save(ctx)
	if createErr != nil {
		return nil, fmt.Errorf("create agent access token: %w", createErr)
	}
	return &rez.CreatedAgentAccessToken{Token: token, Secret: string(secret)}, nil
}

func (s *AgentAccessTokenService) ListAgentAccessTokens(ctx context.Context) ([]*ent.AgentAccessToken, error) {
	userID, userErr := s.tokenUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	return s.db.Client(ctx).AgentAccessToken.Query().
		Where(aat.UserID(userID)).
		Order(ent.Desc(aat.FieldCreatedAt), ent.Desc(aat.FieldID)).
		All(ctx)
}

func (s *AgentAccessTokenService) RevokeAgentAccessToken(ctx context.Context, id uuid.UUID) (*ent.AgentAccessToken, error) {
	userID, userErr := s.tokenUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	revoke := s.db.Client(ctx).AgentAccessToken.Update().
		Where(aat.ID(id), aat.UserID(userID), aat.RevokedAtIsNil()).
		SetRevokedAt(s.clock.Now())
	if revokeErr := revoke.Exec(ctx); revokeErr != nil {
		return nil, fmt.Errorf("revoke agent access token: %w", revokeErr)
	}
	return s.db.Client(ctx).AgentAccessToken.Query().
		Where(aat.ID(id), aat.UserID(userID)).
		Only(ctx)
}

// TouchAgentAccessToken marks the context's agent access token used now. Last use is recorded to the minute, so
// most requests write nothing. A token of another kind is not an agent access token, whatever its ID.
func (s *AgentAccessTokenService) TouchAgentAccessToken(ctx context.Context) error {
	token, viaToken := execution.GetContext(ctx).Token()
	if !viaToken || token.Kind != rez.TokenKindAgentAccess {
		return fmt.Errorf("touch agent access token: %w", errs.ErrForbidden)
	}
	tokenID := token.ID
	now := s.clock.Now()
	return s.db.Client(ctx).AgentAccessToken.Update().
		Where(aat.ID(tokenID), aat.Or(aat.LastUsedAtIsNil(), aat.LastUsedAtLTE(now.Add(-time.Minute)))).
		SetLastUsedAt(now).
		Exec(ctx)
}
