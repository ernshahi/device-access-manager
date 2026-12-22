package dashboard

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const (
	maxPeople     = 50  // shown at once
	maxChanges    = 200 // shown at once
	passwordLasts = 72 * time.Hour
	minPassword   = 12               // characters
	maxPassword   = 72               // bytes; bcrypt cannot use more
	recentSignIn  = 10 * time.Minute // to change the SSH key without a password
)

func bad(text string) failure { return failure{http.StatusBadRequest, text} }

// adminProblems are the refusals that an administrator is told about.
var adminProblems = map[error]failure{
	store.ErrNotFound:      notFound,
	store.ErrNotAdmin:      {http.StatusForbidden, "Your role does not allow this."},
	store.ErrOwnAccount:    {http.StatusForbidden, "Another administrator has to do this for you."},
	store.ErrNameTaken:     {http.StatusConflict, "This name is already used."},
	store.ErrCompanyTaken:  {http.StatusConflict, "Someone else has this company account."},
	store.ErrNoTeam:        {http.StatusConflict, "This team does not exist any more."},
	store.ErrStale:         {http.StatusConflict, "Someone else changed this in the meantime. Close the form, look at it again and repeat your change."},
	store.ErrOwnTeam:       {http.StatusForbidden, "You are in this team, so another administrator has to give it this device."},
	store.ErrNeedsPassword: {http.StatusBadRequest, needsPassword},
	store.ErrSignInAgain:   {http.StatusForbidden, "It is too long since you signed in. Sign out and in again, then repeat this."},
	store.ErrOtherTeam:     {http.StatusForbidden, "You can only do this for the devices and members of your own team."},
	store.ErrCoversAll:     {http.StatusForbidden, "This team covers all devices, so an administrator has to change who is in it."},
	store.ErrOnlyAdmins:    {http.StatusForbidden, "Only an administrator can choose or remove team admins."},
	store.ErrNotInTeam:     {http.StatusConflict, "This person is not in the team any more."},
	store.ErrAlreadyInIt:   {http.StatusConflict, "This person is already in the team."},
	store.ErrPassword:      {http.StatusConflict, "Your password was changed in the meantime. Sign in again."},
}

// managed finishes a change of people, teams or devices, so that it counts at once.
func (s *Server) managed(ctx context.Context, by, what, subject string, err error) error {
	for known, f := range adminProblems {
		if errors.Is(err, known) {
			return f
		}
	}
	if err != nil {
		return err
	}
	s.log.Info(what, "subject", subject, "by", by)
	if err := s.dir.Refresh(ctx, s.db); err != nil {
		s.log.Warn("the change takes effect a moment later", "error", err.Error())
	}
	return nil
}

func (s *Server) people(r *http.Request, _ string) (any, error) {
	found, total, err := s.db.FindPeople(r.Context(), searchText(r), maxPeople)
	return map[string]any{"total": total, "items": found}, err
}

func cleanKey(s string) (string, error) {
	key, err := gateway.CleanKey(s)
	if errors.Is(err, gateway.ErrWeakKey) {
		return "", bad("This SSH key is too weak. Make a new one with ssh-keygen -t ed25519.")
	}
	if err != nil {
		return "", bad("This is not an SSH public key. It is one line that starts with, for example, ssh-ed25519.")
	}
	return key, nil
}

// tidyPerson checks what an administrator entered about someone.
func tidyPerson(d *store.PersonDetails) error {
	for _, r := range d.Roles {
		if !gateway.ValidRole(r) {
			return bad("Choose roles from the list.")
		}
	}
	d.CompanyID = strings.TrimSpace(d.CompanyID)
	if len(d.CompanyID) > 200 || strings.ContainsFunc(d.CompanyID, unicode.IsControl) {
		return bad("This company account is not valid.")
	}
	if d.AuthorizedKey = strings.TrimSpace(d.AuthorizedKey); d.AuthorizedKey != "" {
		key, err := cleanKey(d.AuthorizedKey)
		if err != nil {
			return err
		}
		d.AuthorizedKey = key
	}
	return nil
}

// newPassword returns a password to give to someone once, and its hash.
func newPassword() (password, hash string, err error) {
	password = rand.Text()
	hash, err = gateway.HashPassword(password)
	return password, hash, err
}

func (s *Server) addPerson(r *http.Request, user string) (any, error) {
	var in struct {
		store.PersonDetails
		Name     string
		Password bool // whether they get one
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if !gateway.ValidName(in.Name) {
		return nil, bad("Use up to 64 letters, digits, dots, dashes and underscores for the name, without spaces.")
	}
	if err := tidyPerson(&in.PersonDetails); err != nil {
		return nil, err
	}
	var password, hash string
	if in.Password {
		var err error
		if password, hash, err = newPassword(); err != nil {
			return nil, err
		}
	}
	err := s.db.AddPerson(r.Context(), user, in.Name, in.PersonDetails, hash, passwordLasts)
	if err := s.managed(r.Context(), user, "person added", in.Name, err); err != nil {
		return nil, err
	}
	return map[string]string{"password": password}, nil
}

func (s *Server) changePerson(r *http.Request, user string) (any, error) {
	var in struct {
		store.PersonDetails
		Before *store.PersonDetails // what the form showed at first
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if in.Before == nil {
		return nil, bad("The request does not say what was there before.")
	}
	if err := tidyPerson(&in.PersonDetails); err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	return nil, s.managed(r.Context(), user, "person changed", name, s.db.ChangePerson(r.Context(), user, name, *in.Before, in.PersonDetails))
}

func (s *Server) resetPassword(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	password, hash, err := newPassword()
	if err != nil {
		return nil, err
	}
	err = s.db.ResetPassword(r.Context(), user, name, hash, passwordLasts)
	if err := s.managed(r.Context(), user, "password reset", name, err); err != nil {
		return nil, err
	}
	return map[string]string{"password": password}, nil
}

func (s *Server) turnOff(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	return nil, s.managed(r.Context(), user, "person turned off", name, s.db.TurnOff(r.Context(), user, name))
}

func (s *Server) turnOn(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	return nil, s.managed(r.Context(), user, "person turned on", name, s.db.TurnOn(r.Context(), user, name))
}

// managedTeams returns the teams that the person may manage, or nil for all.
func (s *Server) managedTeams(user string) []string {
	if s.dir.HasRole(user, gateway.RoleAdmin) {
		return nil
	}
	return s.dir.Manages(user)
}

func (s *Server) teams(r *http.Request, user string) (any, error) {
	teams, err := s.db.Teams(r.Context())
	if mine := s.managedTeams(user); mine != nil {
		teams = slices.DeleteFunc(teams, func(t store.TeamInfo) bool { return !slices.Contains(mine, t.Name) })
	}
	return withNow(teams, err)
}

// candidates finds people to put in a team. Team admins see no more about them
// than this.
func (s *Server) candidates(r *http.Request, _ string) (any, error) {
	type candidate struct {
		Name  string       `json:"name"`
		Roles []store.Role `json:"roles"`
	}
	found, _, err := s.db.FindPeople(r.Context(), searchText(r), maxPeople)
	out := []candidate{}
	for _, p := range found {
		if p.TurnedOff == nil {
			out = append(out, candidate{p.Name, p.Roles})
		}
	}
	return withNow(out, err)
}

type memberForm struct {
	Team  string `json:"team"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
}

func (s *Server) addMember(r *http.Request, user string) (any, error) {
	var in memberForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team member added", in.Name, s.db.AddMember(r.Context(), user, in.Team, in.Name))
}

func (s *Server) removeMember(r *http.Request, user string) (any, error) {
	var in memberForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team member removed", in.Name, s.db.RemoveMember(r.Context(), user, in.Team, in.Name))
}

func (s *Server) setTeamAdmin(r *http.Request, user string) (any, error) {
	var in memberForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team admin changed", in.Name, s.db.SetTeamAdmin(r.Context(), user, in.Team, in.Name, in.Admin))
}

type teamForm struct {
	Name       string `json:"name"`
	NewName    string `json:"new_name"`
	AllDevices bool   `json:"all_devices"`
	Before     bool   `json:"before"` // all_devices when the form was opened
}

func tidyTeamName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", bad("Give the team a name of up to 64 characters.")
	}
	return name, nil
}

func (s *Server) addTeam(r *http.Request, user string) (any, error) {
	var in teamForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	name, err := tidyTeamName(in.Name)
	if err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team added", name, s.db.AddTeam(r.Context(), user, name, in.AllDevices))
}

func (s *Server) changeTeam(r *http.Request, user string) (any, error) {
	var in teamForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	name, err := tidyTeamName(in.NewName)
	if err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team changed", in.Name, s.db.ChangeTeam(r.Context(), user, in.Name, name, in.Before, in.AllDevices))
}

func (s *Server) removeTeam(r *http.Request, user string) (any, error) {
	var in teamForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "team removed", in.Name, s.db.RemoveTeam(r.Context(), user, in.Name))
}

func (s *Server) changes(r *http.Request, _ string) (any, error) {
	return withNow(s.db.Changes(r.Context(), searchText(r), maxChanges))
}

// ownPassword lets anyone replace their password. They are then signed out.
func (s *Server) ownPassword(r *http.Request, user string) (any, error) {
	var in struct{ Current, New string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	switch {
	case utf8.RuneCountInString(in.New) < minPassword:
		return nil, bad("Use at least 12 characters for the new password.")
	case len(in.New) > maxPassword:
		return nil, bad("The new password is too long. Use at most 72 characters.")
	case in.New == in.Current:
		return nil, bad("Choose a password that is different from the current one.")
	}
	old, err := s.passwordAgain(r.Context(), user, in.Current)
	if err != nil {
		return nil, err
	}
	hash, err := gateway.HashPassword(in.New)
	if err != nil {
		return nil, err
	}
	err = s.db.ChangeOwnPassword(r.Context(), user, old, hash)
	return nil, s.managed(r.Context(), user, "password changed", user, err)
}

// passwordAgain checks the password of someone who is signed in, before they
// change how they sign in. It returns the hash that it was compared with.
func (s *Server) passwordAgain(ctx context.Context, user, password string) (hash string, err error) {
	free, ok := s.checkingPassword(ctx)
	if !ok {
		return "", busy
	}
	defer free()
	if !s.mayTry(user) {
		return "", failure{http.StatusTooManyRequests, "Too many wrong passwords. Wait a minute, then try again."}
	}
	hash, ok = s.dir.CheckPassword(user, password)
	if !ok {
		s.log.Warn("a change was refused: the current password was wrong", "user", user)
		return "", bad("The current password is not right.")
	}
	s.forgive(user)
	return hash, nil
}

func (s *Server) ownKey(_ *http.Request, user string) (any, error) {
	return map[string]string{"fingerprint": s.dir.KeyOf(user)}, nil
}

// changeOwnKey lets engineers replace the SSH key they connect with. They prove
// again who they are, because a key keeps working after they sign out.
func (s *Server) changeOwnKey(r *http.Request, user string) (any, error) {
	var in struct{ Key, Password string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(in.Key)
	if key != "" {
		var err error
		if key, err = cleanKey(key); err != nil {
			return nil, err
		}
	}
	proof := store.Proof{Within: recentSignIn}
	if s.dir.PasswordHash(user) != "" {
		var err error
		if proof.PasswordHash, err = s.passwordAgain(r.Context(), user, in.Password); err != nil {
			return nil, err
		}
	} else if c, err := r.Cookie(cookieName); err == nil {
		proof.Token = c.Value
	}
	return nil, s.managed(r.Context(), user, "SSH key changed", user, s.db.ChangeOwnKey(r.Context(), user, proof, key, signInLasts))
}
