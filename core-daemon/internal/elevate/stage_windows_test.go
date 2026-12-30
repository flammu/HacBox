package elevate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestStagedServiceIndependentOfPortableFile(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(t.TempDir(), "core")
	for _, v := range []string{"first", "update"} {
		if err := os.WriteFile(source, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		j, err := stageServiceUpdate(source, dir)
		if err != nil {
			t.Fatal(err)
		}
		j.commit()
		os.Remove(source)
		data, err := os.ReadFile(filepath.Join(dir, "hacbox-core.exe"))
		if err != nil || string(data) != v {
			t.Fatal("service staging")
		}
	}
}

func TestSkipUnchangedStagedImage(t *testing.T) {
	src := filepath.Join(t.TempDir(), "core")
	dst := filepath.Join(t.TempDir(), "hacbox-core.exe")
	for _, f := range []string{src, dst} {
		if err := os.WriteFile(f, []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	before, _ := h.Stat()
	if _, err := stageServiceUpdate(src, filepath.Dir(dst)); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(dst)
	if !os.SameFile(before, after) {
		t.Fatal("identical staged file was replaced")
	}
}

func TestStagedServiceRollback(t *testing.T) {
	src := filepath.Join(t.TempDir(), "core")
	dir := t.TempDir()
	dst := filepath.Join(dir, "hacbox-core.exe")
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := stageServiceUpdate(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !sameServiceFile(src, dst) {
		t.Fatal("core was not updated")
	}
	if err := j.rollback(&updateLogger{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "old" {
		t.Fatal("did not restore old core")
	}
}

func TestServiceBindingTracksOnlyOwningInstallation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "App With Spaces")
	service := filepath.Join(t.TempDir(), "HacBoxService")
	src := filepath.Join(root, "resources", "bin", "hacbox-core.exe")
	cmd := `"` + filepath.Join(service, "hacbox-core.exe") + `" --service --data-dir "Test Data" --ruleset-dir "` + filepath.Join(root, "resources", "rulesets") + `"`
	b := matchServiceBinding(cmd, src, service)
	if !b.here || b.stagedDir != service || b.dataDir != "Test Data" {
		t.Fatal("protected service not recognized")
	}
	if matchServiceBinding(cmd, filepath.Join(t.TempDir(), "resources", "bin", "hacbox-core.exe"), service).here {
		t.Fatal("another installation claimed this service")
	}
	if !matchServiceBinding(`"`+src+`" --service`, src, service).here {
		t.Fatal("legacy service not recognized")
	}
	if err := os.MkdirAll(filepath.Dir(src), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if !b.needsUpdate(root) {
		t.Fatal("stopped or stale staged service not synchronized")
	}
}

type pendingService struct {
	state    svc.State
	controls int
	queryErr error
}

func (s *pendingService) Start(...string) error      { return nil }
func (s *pendingService) Query() (svc.Status, error) { return svc.Status{State: s.state}, s.queryErr }
func (s *pendingService) Control(cmd svc.Cmd) (svc.Status, error) {
	s.controls++
	s.state = svc.StopPending
	return s.Query()
}

func TestUpdateRequiresConfirmedStop(t *testing.T) {
	for _, v := range []struct {
		state    svc.State
		controls int
		ok       bool
	}{
		{svc.Stopped, 0, true}, {svc.StopPending, 0, false}, {svc.Running, 1, false},
	} {
		s := &pendingService{state: v.state}
		if err := stopAndWait(s, 0); (err == nil) != v.ok || s.controls != v.controls {
			t.Errorf("state %v: %v commands=%d", v.state, err, s.controls)
		}
	}
	if stopAndWait(&pendingService{queryErr: errors.New("scm unavailable")}, 0) == nil {
		t.Fatal("failed query treated as stopped")
	}
}

func TestServiceStageRollbackAfterDriverFailure(t *testing.T) {
	source, dest := t.TempDir(), t.TempDir()
	for _, name := range []string{"hacbox-core.exe", "WinDivert.dll", "WinDivert64.sys"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dll := filepath.Join(dest, "WinDivert.dll")
	if err := os.WriteFile(dll, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dest, "WinDivert64.sys"), 0700); err != nil {
		t.Fatal(err)
	}
	j, err := stageServiceUpdate(filepath.Join(source, "hacbox-core.exe"), dest)
	if err == nil || len(j.replaced) != 1 {
		t.Fatalf("expected a partial copy then a driver error, got %v", err)
	}
	if err := j.rollback(&updateLogger{}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dll); err != nil || string(data) != "old" {
		t.Fatal("lost original DLL")
	}
}

func TestServiceStartAcceptanceIsNotReadiness(t *testing.T) {
	for _, state := range []svc.State{svc.Stopped, svc.StartPending, svc.Running} {
		err := startAndWait(&pendingService{state: state}, 0)
		if (err == nil) != (state == svc.Running) {
			t.Errorf("state %d: %v", state, err)
		}
	}
}

func TestLegacyUpdaterCannotSkipSameDirectoryMSI(t *testing.T) {
	install := filepath.Join(t.TempDir(), "Old install")
	src := filepath.Join(install, "resources", "bin", "hacbox-core.exe")
	service := filepath.Join(t.TempDir(), "Service")
	b := matchServiceBinding(`"`+src+`" --service --data-dir "Test Data" --user-sid=S-1-5-21-1-2-3-1001`, src, service)
	cmd, err := b.migratedCommand()
	if err != nil {
		t.Fatal(err)
	}
	migrated := matchServiceBinding(cmd, src, service)
	if !migrated.here || migrated.legacyCommand != "" || migrated.dataDir != "Test Data" || serviceOption(cmd, "--user-sid") != "S-1-5-21-1-2-3-1001" {
		t.Fatal("lost service ownership or arguments")
	}
	if err := os.MkdirAll(filepath.Dir(src), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(service, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := WindowsUpdatePlan{InstallDir: install, MsiPath: "test.msi"}
	cancel := errors.New("cancel")
	err = applyWindowsPackage(&plan, b, func(bool) error { return cancel }, func() error { t.Fatal("MSI ran before migration"); return nil })
	if !errors.Is(err, cancel) {
		t.Fatal(err)
	}
	order := ""
	err = applyWindowsPackage(&plan, b, func(elevated bool) error {
		if !elevated {
			t.Fatal("missing elevation")
		}
		order += "stage "
		return stageServiceFile(src, filepath.Join(service, "hacbox-core.exe"))
	}, func() error {
		order += "MSI "
		return os.WriteFile(src, []byte("new"), 0600)
	})
	if err != nil || order != "stage MSI stage " || migrated.needsUpdate(install) {
		t.Fatal(order, err)
	}
	for _, current := range []serviceBinding{migrated, matchServiceBinding(cmd, filepath.Join(t.TempDir(), "other.exe"), service)} {
		err = applyWindowsPackage(&plan, current, func(bool) error { t.Fatal("restarted identical or unowned service"); return nil }, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	err = applyWindowsPackage(&plan, migrated, func(bool) error { t.Fatal("updated after MSI failure"); return nil }, func() error { return cancel })
	if !errors.Is(err, cancel) {
		t.Fatal(err)
	}
	for _, running := range []bool{true, false} {
		b.running = running
		if !b.needsUpdate(install) {
			t.Errorf("legacy binding not migrated, running=%v", running)
		}
	}
}

func TestServiceImageUnlocksAfterStop(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "new"), filepath.Join(dir, "old")
	for _, f := range []string{src, dst} {
		if err := os.WriteFile(f, []byte(filepath.Base(f)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	open, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { time.Sleep(120 * time.Millisecond); open.Close(); close(done) }()
	err = stageServiceFile(src, dst)
	<-done
	if err != nil || !sameServiceFile(src, dst) {
		t.Fatal("failed to replace released image", err)
	}
}
