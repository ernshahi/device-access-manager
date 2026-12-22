package store_test

import (
	"testing"

	"device-access-manager/internal/store"
)

func TestFileImportDoesNotUndoTheDevicesPage(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	devices := store.Directory{Devices: exampleDirectory().Devices}
	want(t, s.Import(ctx, devices, false), nil)
	after := store.DeviceDetails{Address: "192.0.2.3:22", Username: "gw", HostKey: "hk"}
	want(t, s.SaveDevice(ctx, "ada", store.DeviceChange{Name: "r3", After: after}), store.ErrNeedsPassword)
	want(t, s.SaveDevice(ctx, "alice", store.DeviceChange{Name: "r3", After: after, SealedPassword: []byte{1}}), store.ErrNotAdmin)
	want(t, s.SaveDevice(ctx, "ada", store.DeviceChange{Name: "r3", After: after, SealedPassword: []byte{1}}), nil)
	want(t, s.Import(ctx, devices, false), store.ErrChangedOnPage)
	want(t, s.Import(ctx, store.Directory{Users: withoutDevices().Users, Teams: withoutDevices().Teams}, false), nil)
	want(t, s.Import(ctx, devices, false), store.ErrChangedOnPage) // the import of people did not hide it
	want(t, s.Import(ctx, devices, true), nil)
	found, total, err := s.FindDevices(ctx, "", nil, 2)
	if err != nil || total != 3 || len(found) != 2 {
		t.Errorf("%v, %d, %+v", err, total, found)
	}
	if found, _, _ := s.FindDevices(ctx, "192.0.2.3", nil, 2); len(found) != 1 || found[0].TurnedOff == nil {
		t.Errorf("got %+v", found)
	}
}

func withoutDevices() store.Directory {
	d := exampleDirectory()
	d.Devices = nil
	return d
}
