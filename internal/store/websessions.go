package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SignIn identifies a web sign-in without giving away its token. The zero value
// is none.
type SignIn [sha256.Size]byte

// SignInOf returns the sign-in that the token belongs to.
func SignInOf(token string) SignIn { return sha256.Sum256([]byte(token)) }

// WebSession is someone signed in to the web app.
type WebSession struct {
	User       string
	MustChange bool // they have to choose their own password first
}

// Credential is what someone proved to be theirs when they signed in: the
// password with this hash, or this company account.
type Credential struct{ PasswordHash, CompanyID string }

// StartWebSession remembers that whoever has the token is signed in. It fails
// with ErrNotFound if the credential is not the person's any more, because it
// may have been replaced while it was checked.
func (s *Store) StartWebSession(ctx context.Context, token, user string, c Credential, lasts time.Duration) error {
	if (c.PasswordHash == "") == (c.CompanyID == "") {
		return errors.New("a sign-in needs one credential")
	}
	h := sha256.Sum256([]byte(token))
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE ends_at <= now()`); err != nil {
			return err
		}
		// Not for someone who was turned off a moment ago. FOR SHARE makes this
		// wait for a change that is under way.
		tag, err := tx.Exec(ctx, `INSERT INTO web_sessions (token_hash, username, ends_at, must_change)
			SELECT $1, name, now() + $3, $4 <> '' AND password_expires_at IS NOT NULL FROM users
			WHERE name = $2 AND turned_off_at IS NULL AND ($5 = '' OR company_id = $5)
			AND ($4 = '' OR password_hash = $4 AND (password_expires_at IS NULL OR password_expires_at > now()))
			FOR SHARE`, h[:], user, lasts, c.PasswordHash, c.CompanyID)
		return changed(tag, err)(ErrNotFound)
	})
}

// WebSession returns who has the token, or nil.
func (s *Store) WebSession(ctx context.Context, token string) (*WebSession, error) {
	h := sha256.Sum256([]byte(token))
	var v WebSession
	err := s.db.QueryRow(ctx, `SELECT username, must_change FROM web_sessions WHERE token_hash = $1 AND ends_at > now()`, h[:]).Scan(&v.User, &v.MustChange)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

// EndWebSession signs out whoever has the token.
func (s *Store) EndWebSession(ctx context.Context, token string) error {
	h := sha256.Sum256([]byte(token))
	_, err := s.db.Exec(ctx, `DELETE FROM web_sessions WHERE token_hash = $1`, h[:])
	return err
}

// SignedIn returns who is signed in with each of these. Those that have ended
// are missing.
func (s *Store) SignedIn(ctx context.Context, signIns []SignIn) (map[SignIn]string, error) {
	out := map[SignIn]string{}
	if len(signIns) == 0 {
		return out, nil
	}
	hashes := make([][]byte, len(signIns))
	for i := range signIns {
		hashes[i] = signIns[i][:]
	}
	rows, err := s.db.Query(ctx, `SELECT token_hash, username FROM web_sessions WHERE token_hash = ANY($1) AND ends_at > now()`, hashes)
	if err != nil {
		return nil, err
	}
	var hash []byte
	var user string
	_, err = pgx.ForEachRow(rows, []any{&hash, &user}, func() error {
		if len(hash) != sha256.Size {
			return errors.New("a web sign-in has a wrong hash")
		}
		out[SignIn(hash)] = user
		return nil
	})
	return out, err
}
