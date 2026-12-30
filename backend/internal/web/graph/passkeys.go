package graph

import (
	"errors"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// passkeyType は、パスキーの ID に付ける型の名前。
const passkeyType = "Passkey"

// reasonLastPasskey は、パスワードを持たないユーザーの最後のパスキーなので消せないことを表す、extensions.reason の値 (#3335)。
const reasonLastPasskey = "last_passkey"

// errPasskeysUnavailable は、パスキーを扱う設定がないことを表す。
var errPasskeysUnavailable = errors.New("passkeys are not configured")

func passkeyOf(passkey *auth.Passkey) *model.Passkey {
	return &model.Passkey{
		ID:         GlobalID(passkeyType, passkey.ID.String()),
		Name:       passkey.Name,
		RpID:       passkey.RPID,
		CreatedAt:  passkey.CreatedAt,
		LastUsedAt: passkey.LastUsedAt,
		Deletable:  passkey.Deletable,
	}
}

func parsePasskeyID(globalID string) (uuid.UUID, error) {
	typeName, raw, err := ParseGlobalID(globalID)
	if err != nil || typeName != passkeyType {
		return uuid.Nil(), NewError(CodeBadUserInput, "invalid passkey ID")
	}
	passkeyID, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil(), NewError(CodeBadUserInput, "invalid passkey ID")
	}

	return passkeyID, nil
}
