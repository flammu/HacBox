//go:build windows

package elevate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const ServiceName = "HacBoxCoreService"
const ServiceDisplayName = "HacBox Core Network Service"
const ServiceDescription = "Provides elevated TUN and per-app routing capabilities for HacBox Desktop."

var (
	shell32DLL        = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32DLL.NewProc("ShellExecuteW")
)

func CurrentUserSID() string {
	tok, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return ""
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return ""
	}
	return tu.User.Sid.String()
}

func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// The process launch context cannot change during its lifetime. Probing it
// for each snapshot would enumerate the process tree on the selector path.
var serviceProcess = sync.OnceValue(func() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
})

func IsRunningAsService() bool { return serviceProcess() }

func Status(coreExecPath string) model.PrivilegeStatus {
	elevated := IsElevated()
	asService := IsRunningAsService()
	installed, running := queryServiceState()
	st := model.PrivilegeStatus{
		Platform:           "windows",
		IsElevated:         elevated,
		ServiceInstalled:   installed,
		ServiceRunning:     running,
		TunReady:           elevated || asService,
		WinBridgeAvailable: winbridge.Available(coreExecPath),
		CoreExecutablePath: coreExecPath,
	}
	if asService || elevated {
		st.Message = "HacBoxCoreService is active"
	} else if running {
		st.Message = "HacBoxCoreService needs restart to match updated HacBox"
	} else if installed {
		st.Message = "Service installed but stopped"
	} else {
		st.Message = "Install HacBoxCoreService (1-time UAC) to enable TUN mode"
	}
	return st
}

// queryServiceState opens SCM with read-only SC_MANAGER_CONNECT + SERVICE_QUERY_STATUS
// so standard (non-admin) desktop processes can reliably inspect HacBoxCoreService without ERROR_ACCESS_DENIED.
func queryServiceState() (installed bool, running bool) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, false
	}
	defer windows.CloseServiceHandle(scm)

	namePtr, err := windows.UTF16PtrFromString(ServiceName)
	if err != nil {
		return false, false
	}
	svcHandle, err := windows.OpenService(scm, namePtr, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false, false
	}
	defer windows.CloseServiceHandle(svcHandle)

	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(svcHandle, &st); err != nil {
		return true, false
	}
	return true, st.CurrentState == windows.SERVICE_RUNNING
}

func fileSHA256Hex(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cleanupStaleBinBackups(binDir string) {
	if strings.TrimSpace(binDir) == "" {
		return
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".old") {
			_ = os.Remove(filepath.Join(binDir, entry.Name()))
		}
	}
}

func endpointReachable(dataDir string, minStartedAt int64, expectedSHA256 string) bool {
	if dataDir == "" {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "service-endpoint.json"))
	if err != nil {
		return false
	}
	var ep struct {
		Addr         string `json:"addr"`
		Token        string `json:"token"`
		StartedAt    int64  `json:"startedAt"`
		BinarySHA256 string `json:"binarySha256"`
	}
	if err := json.Unmarshal(raw, &ep); err != nil || ep.Addr == "" || ep.Token == "" {
		return false
	}
	if minStartedAt > 0 && ep.StartedAt < minStartedAt {
		return false
	}
	if expectedSHA256 != "" && !strings.EqualFold(strings.TrimSpace(ep.BinarySHA256), expectedSHA256) {
		return false
	}
	conn, err := net.DialTimeout("tcp", ep.Addr, 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// RequestInstallService spawns an elevated UAC helper if not already elevated,
// registering and starting HacBoxCoreService bound to dataDir + rulesetDir.
func RequestInstallService(coreExecPath, dataDir, rulesetDir string) error {
	if coreExecPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		coreExecPath = exe
	}
	userSID := CurrentUserSID()
	expectedSHA := fileSHA256Hex(coreExecPath)
	triggerAt := model.NowMs() - 1000
	if IsElevated() {
		if err := InstallAndStartServiceDirect(coreExecPath, dataDir, rulesetDir, userSID); err != nil {
			return err
		}
	} else {
		args := fmt.Sprintf(`--install-service --data-dir "%s" --ruleset-dir "%s" --user-sid "%s"`, dataDir, rulesetDir, userSID)
		if err := runElevated(coreExecPath, args); err != nil {
			return err
		}
	}

	// Wait for SCM to bring service to SERVICE_RUNNING AND for its TCP endpoint to come online.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		_, running := queryServiceState()
		if running && endpointReachable(dataDir, triggerAt, expectedSHA) {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	installed, running := queryServiceState()
	if running {
		return nil
	}
	if installed {
		return fmt.Errorf("HacBoxCoreService installed, but failed to enter RUNNING state")
	}
	return fmt.Errorf("HacBoxCoreService installation did not complete (UAC cancelled or blocked)")
}

func RequestUninstallService(coreExecPath string) error {
	if coreExecPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		coreExecPath = exe
	}
	if IsElevated() {
		return UninstallServiceDirect()
	}
	if err := runElevated(coreExecPath, "--uninstall-service"); err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		installed, _ := queryServiceState()
		if !installed {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return nil
}

func protectedServiceDir() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "HacBoxService"), nil
}

func InstallAndStartServiceDirect(coreExecPath, dataDir, rulesetDir, userSID string) error {
	serviceDir, err := protectedServiceDir()
	if err != nil {
		return err
	}
	if err = prepareServiceDir(serviceDir); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect SCM: %w", err)
	}
	defer m.Disconnect()

	svcArgs := []string{
		"--service",
		"--data-dir", dataDir,
		"--ruleset-dir", rulesetDir,
	}
	if strings.TrimSpace(userSID) != "" {
		svcArgs = append(svcArgs, "--user-sid", strings.TrimSpace(userSID))
	}

	existing, openErr := m.OpenService(ServiceName)
	var wasRunning bool
	if openErr == nil {
		defer existing.Close()
		st, err := existing.Query()
		if err != nil {
			return err
		}
		wasRunning = st.State != svc.Stopped && st.State != svc.StopPending
		if err := stopAndWait(existing, 12*time.Second); err != nil {
			return err
		}
	} else if !errors.Is(openErr, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return openErr
	}
	logger := &updateLogger{}
	files, err := stageServiceUpdate(coreExecPath, serviceDir)
	restore := func(cause error) error {
		if rb := files.rollback(logger); rb != nil {
			return errors.Join(cause, rb)
		}
		if wasRunning {
			return errors.Join(cause, startAndWait(existing, 12*time.Second))
		}
		return cause
	}
	if err != nil {
		return restore(err)
	}
	if existing != nil {
		cfg, err := existing.Config()
		if err != nil {
			return restore(err)
		}
		prev := cfg
		cfg.BinaryPathName = windows.ComposeCommandLine(append([]string{filepath.Join(serviceDir, "hacbox-core.exe")}, svcArgs...))
		cfg.StartType = mgr.StartAutomatic
		// UpdateConfig may have already changed the image path when a later
		// configuration call fails.
		if err := existing.UpdateConfig(cfg); err != nil {
			return restore(errors.Join(err, existing.UpdateConfig(prev)))
		}
		if err := startAndWait(existing, 12*time.Second); err != nil {
			if stopErr := stopAndWait(existing, 8*time.Second); stopErr != nil {
				return errors.Join(err, stopErr)
			}
			return restore(errors.Join(err, existing.UpdateConfig(prev)))
		}
		files.commit()
		return nil
	}
	// Clean any *.old binaries left behind when an earlier non-elevated update renamed the locked core.
	cleanupStaleBinBackups(filepath.Dir(coreExecPath))

	var s *mgr.Service
	for attempt := 0; attempt < 12; attempt++ {
		s, err = m.CreateService(
			ServiceName,
			filepath.Join(serviceDir, "hacbox-core.exe"),
			mgr.Config{
				DisplayName: ServiceDisplayName,
				Description: ServiceDescription,
				StartType:   mgr.StartAutomatic,
			},
			svcArgs...,
		)
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) || errors.Is(err, windows.ERROR_SERVICE_EXISTS) {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		break
	}
	if err != nil {
		return restore(fmt.Errorf("create service: %w", err))
	}
	defer s.Close()

	if err := startAndWait(s, 12*time.Second); err != nil {
		if stopErr := stopAndWait(s, 8*time.Second); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		return restore(errors.Join(fmt.Errorf("start service: %w", err), s.Delete()))
	}
	files.commit()
	return nil
}

func UninstallServiceDirect() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	s, err := m.OpenService(ServiceName)
	if err != nil {
		return nil
	}
	defer s.Close()

	_, _ = s.Control(svc.Stop)
	for i := 0; i < 20; i++ {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return s.Delete()
}

func runElevated(exe, params string) error {
	verbPtr, _ := syscall.UTF16PtrFromString("runas")
	exePtr, _ := syscall.UTF16PtrFromString(exe)
	paramPtr, _ := syscall.UTF16PtrFromString(params)
	ret, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(paramPtr)),
		0,
		0, // SW_HIDE
	)
	if ret <= 32 {
		return fmt.Errorf("UAC elevation failed or cancelled (code=%d, err=%v)", ret, callErr)
	}
	return nil
}

type svcHandler struct {
	runFn           func(stopCh <-chan struct{}) error
	stopFn          func()
	onPowerEvent    func(event, source string)
	onDiagLog       func(level int, msg string)
	registerPowerFn func(onEvent func(event string)) (*PowerNotifier, error)
}

func (h *svcHandler) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptPreShutdown | svc.AcceptShutdown | svc.AcceptPowerEvent
	changes <- svc.Status{State: svc.StartPending}

	stopCh := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		errCh <- h.runFn(stopCh)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: accepts}

	// Register Modern Standby / S0ix suspend-resume notifications AFTER entering svc.Running
	// (per Microsoft guidance) so Session 0 services receive PBT_APM* events even when SCM
	// does not deliver legacy S3 SERVICE_CONTROL_POWEREVENT broadcasts.
	var (
		powerSub     *PowerNotifier
		scmPowerDisp *powerEventDispatcher
	)
	if h.onPowerEvent != nil {
		scmPowerDisp = newPowerEventDispatcher(func(ev string) {
			h.onPowerEvent(ev, "windows-service")
		})
		regFn := h.registerPowerFn
		if regFn == nil {
			regFn = StartPowerNotifier
		}
		sub, err := regFn(func(ev string) {
			h.onPowerEvent(ev, "windows-powernotify")
		})
		if err != nil {
			if h.onDiagLog != nil {
				h.onDiagLog(3, fmt.Sprintf("[power] native Windows suspend/resume notification unavailable (falling back to SCM/Electron): %v", err))
			}
		} else if sub != nil {
			powerSub = sub
			if h.onDiagLog != nil {
				h.onDiagLog(4, "[power] registered native Windows suspend/resume notification (PowerRegisterSuspendResumeNotification)")
			}
		}
	}

	cleanupPower := func() {
		if powerSub != nil {
			if err := powerSub.Close(); err != nil && h.onDiagLog != nil {
				h.onDiagLog(3, fmt.Sprintf("[power] unregister native suspend/resume notification failed: %v", err))
			}
			powerSub = nil
		}
		if scmPowerDisp != nil {
			scmPowerDisp.stop(defaultPowerCloseWaitWindow)
			scmPowerDisp = nil
		}
	}

	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.PowerEvent:
				if scmPowerDisp != nil {
					if ev, ok := mapPowerBroadcastEvent(c.EventType); ok {
						scmPowerDisp.enqueue(ev)
					}
				}
			case svc.Stop, svc.PreShutdown, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cleanupPower()
				close(stopCh)
				if h.stopFn != nil {
					h.stopFn()
				}
				return false, 0
			}
		case <-errCh:
			changes <- svc.Status{State: svc.StopPending}
			cleanupPower()
			if h.stopFn != nil {
				h.stopFn()
			}
			return false, 0
		}
	}
}

func RunWindowsService(runFn func(stopCh <-chan struct{}) error, stopFn func(), onPowerEvent func(event string)) error {
	var wrapped func(event, source string)
	if onPowerEvent != nil {
		wrapped = func(event, _ string) {
			onPowerEvent(event)
		}
	}
	return RunWindowsServiceWithPower(runFn, stopFn, wrapped, nil)
}

func RunWindowsServiceWithPower(
	runFn func(stopCh <-chan struct{}) error,
	stopFn func(),
	onPowerEvent func(event, source string),
	onDiagLog func(level int, msg string),
) error {
	return svc.Run(ServiceName, &svcHandler{
		runFn:        runFn,
		stopFn:       stopFn,
		onPowerEvent: onPowerEvent,
		onDiagLog:    onDiagLog,
	})
}

// Use a direct child of Program Files. A writable parent would allow
// replacement of the entire service directory even with a protected DACL.
func prepareServiceDir(dir string) error {
	if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	attr, err := windows.GetFileAttributes(name)
	if err != nil {
		return err
	}
	if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || attr&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fmt.Errorf("invalid service directory")
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;GRGX;;;BU)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// Keep backups beside the protected service, never in a user-writable staging directory.
func stageServiceUpdate(src, dir string) (*mirrorJournal, error) {
	dll, sys := winbridge.ResolveWinDivertPaths(src)
	paths := []string{src}
	if dll != "" {
		paths = []string{dll, sys, src}
	}
	j := &mirrorJournal{}
	for _, path := range paths {
		name := filepath.Base(path)
		if path == src {
			name = "hacbox-core.exe"
		}
		dest := filepath.Join(dir, name)
		if sameServiceFile(path, dest) {
			continue
		}
		if st, err := os.Lstat(dest); err == nil {
			if !st.Mode().IsRegular() {
				return j, fmt.Errorf("invalid service file %s", name)
			}
			if j.backupDir == "" {
				j.backupDir, err = os.MkdirTemp(dir, ".rollback-*")
				if err != nil {
					return j, err
				}
			}
			backup := filepath.Join(j.backupDir, name)
			if err := copyFileDirect(dest, backup); err != nil {
				return j, err
			}
			if err := stageServiceFile(path, dest); err != nil {
				return j, err
			}
			j.replaced = append(j.replaced, mirrorBackupEntry{dstPath: dest, backupPath: backup})
		} else if os.IsNotExist(err) {
			if err := stageServiceFile(path, dest); err != nil {
				return j, err
			}
			j.created = append(j.created, dest)
		} else {
			return j, err
		}
	}
	return j, nil
}

func sameServiceFile(src, dst string) bool {
	st, err := os.Lstat(dst)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	hash := fileSHA256Hex(src)
	return hash != "" && hash == fileSHA256Hex(dst)
}

func stageServiceFile(src, dest string) error {
	if strings.EqualFold(filepath.Clean(src), filepath.Clean(dest)) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// SCM can report Stopped just before the old process releases its image.
	for delay := 50 * time.Millisecond; ; delay *= 2 {
		err = os.Rename(tmp.Name(), dest)
		if delay > time.Second || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
			return err
		}
		time.Sleep(delay)
	}
}
