package store

import (
	"context"
	_ "embed"
	"errors"

	"github.com/jackc/pgx/v5"
)

//go:embed teamadmins.sql
var teamAdminsSchema string

// Problems that a team admin can be told about.
var (
	ErrOtherTeam   = errors.New("this belongs to another team")
	ErrCoversAll   = errors.New("only an administrator can change who is in a team for all devices")
	ErrOnlyAdmins  = errors.New("only an administrator can choose or remove team admins")
	ErrNotInTeam   = errors.New("this person is not in the team")
	ErrAlreadyInIt = errors.New("this person is already in the team")
)

// manager is what someone may manage: everything, or these teams with their
// devices.
type manager struct {
	all   bool
	teams map[string]bool
}

func (m manager) manages(team string) bool { return m.all || m.teams[team] }

// asManager runs one change at a time, for someone who is an administrator or a
// team admin at that moment. The change must check that it is about their teams.
func (s *Store) asManager(ctx context.Context, by string, do func(tx pgx.Tx, m manager) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockDirectory(ctx, tx); err != nil {
			return err
		}
		m := manager{teams: map[string]bool{}}
		var teams []string
		err := tx.QueryRow(ctx, `SELECT 'admin' = ANY (roles), ARRAY(SELECT team FROM team_members WHERE username = name AND admin)
			FROM users WHERE name = $1 AND turned_off_at IS NULL`, by).Scan(&m.all, &teams)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !m.all && len(teams) == 0 {
			return ErrNotAdmin
		}
		for _, t := range teams {
			m.teams[t] = true
		}
		return known(do(tx, m))
	})
}

// changeMembers runs a change of who is in the team. Nobody can change their own
// place in a team, and a team admin cannot change a team for all devices,
// because its approvers decide on the devices of the other teams too.
func (s *Store) changeMembers(ctx context.Context, by, team, name string, do func(tx pgx.Tx, m manager) error) error {
	if by == name {
		return ErrOwnAccount
	}
	return s.asManager(ctx, by, func(tx pgx.Tx, m manager) error {
		if !m.manages(team) {
			return ErrOtherTeam
		}
		var coversAll bool
		err := tx.QueryRow(ctx, `SELECT all_devices FROM teams WHERE name = $1`, team).Scan(&coversAll)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoTeam
		}
		if err != nil {
			return err
		}
		if coversAll && !m.all {
			return ErrCoversAll
		}
		return do(tx, m)
	})
}

// AddMember puts someone in a team.
func (s *Store) AddMember(ctx context.Context, by, team, name string) error {
	return s.changeMembers(ctx, by, team, name, func(tx pgx.Tx, _ manager) error {
		p, err := person(ctx, tx, name)
		if err != nil {
			return err
		}
		if p.TurnedOff != nil {
			return ErrNotFound
		}
		if err := changed(tx.Exec(ctx, `INSERT INTO team_members (team, username) VALUES ($1, $2) ON CONFLICT DO NOTHING`, team, name))(ErrAlreadyInIt); err != nil {
			return err
		}
		return record(ctx, tx, by, "member_added", name, Field{"Team", "", team})
	})
}

// RemoveMember takes someone out of a team. Only an administrator can take out a
// team admin.
func (s *Store) RemoveMember(ctx context.Context, by, team, name string) error {
	return s.changeMembers(ctx, by, team, name, func(tx pgx.Tx, m manager) error {
		var admin bool
		err := tx.QueryRow(ctx, `DELETE FROM team_members WHERE team = $1 AND username = $2 RETURNING admin`, team, name).Scan(&admin)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotInTeam
		}
		if err != nil {
			return err
		}
		if admin && !m.all {
			return ErrOnlyAdmins // which also undoes it
		}
		return record(ctx, tx, by, "member_removed", name, Field{"Team", team, ""})
	})
}

// SetTeamAdmin makes someone who is in the team its admin, or not any more. Only
// an administrator can do that.
func (s *Store) SetTeamAdmin(ctx context.Context, by, team, name string, admin bool) error {
	return s.changeMembers(ctx, by, team, name, func(tx pgx.Tx, m manager) error {
		if !m.all {
			return ErrOnlyAdmins
		}
		if err := changed(tx.Exec(ctx, `UPDATE team_members SET admin = $3 WHERE team = $1 AND username = $2`, team, name, admin))(ErrNotInTeam); err != nil {
			return err
		}
		if admin {
			return record(ctx, tx, by, "team_admin_added", name, Field{"Team", "", team})
		}
		return record(ctx, tx, by, "team_admin_removed", name, Field{"Team", team, ""})
	})
}
