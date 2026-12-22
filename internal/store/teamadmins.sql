-- A team admin manages the devices that the team owns, and who is in the team.
ALTER TABLE team_members ADD COLUMN admin boolean NOT NULL DEFAULT false;
