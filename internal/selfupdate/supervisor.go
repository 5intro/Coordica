package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"debug/buildinfo"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/filelock"
	"coordica/internal/localfile"
)

// SupervisorConfig is a trusted local CLI configuration. Target is a
// dedicated executable, never the supervisor binary itself. Arguments are
// fixed at launch; install requests cannot supply a command, path or URL.
type SupervisorConfig struct {
	Target, Data, APIVersion string
	Args                     []string
	Key                      ed25519.PublicKey
	Stdout, Stderr           io.Writer
}

type managedProcess struct {
	cmd        *exec.Cmd
	dir, nonce string
	build      Build
	done       chan struct{}
	exitErr    error
}

// The official publisher trust anchor is compiled into both app and supervisor.
// An explicitly invalid override fails closed; no release can supply a key.
const officialReleasePublicKey = "1ODV1G58zyEU+OeskSo6QfcxiOXm9doV/s6uLCsUuTA="

// ConfiguredKey is shared by the local launcher and ordinary update manager.
func ConfiguredKey() ed25519.PublicKey {
	key, _ := ConfiguredTrust()
	return key
}

// Validate the launch configuration before creating a lock, starting a child
// or applying any private directory permissions.
func validateSupervisorConfig(c SupervisorConfig) error {
	if len(c.Key) != ed25519.PublicKeySize || c.APIVersion == "" || !filepath.IsAbs(c.Target) || !filepath.IsAbs(c.Data) || !validManagedArguments(c.Args, c.Data) {
		return errors.New("supervisor requires trusted key and a dedicated executable/data directory")
	}
	if filepath.Clean(c.Target) != c.Target || filepath.Clean(c.Data) != c.Data {
		return errors.New("supervised installation paths must be canonical")
	}
	// A cross-drive target cannot be checked with Rel. Reject a volume
	// root before the child can initialize its data directory or ACL.
	if filepath.Dir(c.Data) == c.Data {
		return errors.New("supervised data must be a dedicated directory below the volume root")
	}
	if rel, err := filepath.Rel(c.Data, c.Target); err == nil && filepath.IsLocal(rel) {
		return errors.New("supervised executable must be outside its data directory")
	}
	return nil
}

// Supervise starts a dedicated foreground Center or Runner and follows exact
// update handoffs. The updater must be a different executable so Windows can replace
// the stopped target. This does not authorize starting or stopping arbitrary
// existing processes, nor a shared or externally service-managed installation.
func Supervise(ctx context.Context, c SupervisorConfig) error {
	if err := validateSupervisorConfig(c); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	selfInfo, err := os.Stat(self)
	if err != nil {
		return err
	}
	targetInfo, err := os.Lstat(c.Target)
	if err != nil || !targetInfo.Mode().IsRegular() || os.SameFile(selfInfo, targetInfo) {
		return errors.New("target must be a separate regular executable")
	}
	unlock, err := filelock.Acquire(c.Target + ".update.lock")
	if err != nil {
		return fmt.Errorf("installation already supervised: %w", err)
	}
	defer unlock()
	pendingPath := c.Target + ".update.pending"
	if _, e := os.Lstat(pendingPath); !errors.Is(e, os.ErrNotExist) {
		return errors.New("prior activation may be incomplete; inspect preserved recovery evidence before launch")
	}
	root, err := os.MkdirTemp(filepath.Dir(c.Target), ".coordica-supervision-*")
	if err != nil {
		return err
	}
	if err = localfile.Protect(root); err != nil {
		return err
	}
	// Keep the control/incident directory on disk for diagnosis, especially
	// after an interrupted activation. No automatic replay on supervisor restart.
	var children []*managedProcess
	defer func() {
		for _, child := range children {
			<-child.done
		}
	}()
	launch := func(b Build) (*managedProcess, error) {
		child, e := launchManaged(c, root, b)
		if e == nil {
			children = append(children, child)
		}
		return child, e
	}
	current, err := readInstalledBuild(c.Target)
	if err != nil {
		return err
	}
	child, err := launch(current)
	if err != nil {
		return err
	}
	if err = child.awaitReady(ctx); err != nil {
		return err
	}
	return superviseManagedLoop(ctx, c, pendingPath, launch, child, current)
}

// The installation lease is held by the caller for this entire loop. Offline
// maintenance can enter it after its already-verified successor is ready.
func superviseManagedLoop(ctx context.Context, c SupervisorConfig, pendingPath string, launch func(Build) (*managedProcess, error), child *managedProcess, current Build) error {
	var err error
	for {
		select {
		case <-ctx.Done():
			// Parent cancellation is not child stop proof. Leave the existing
			// process alone unless it elects to exit from its own signal handler.
			return ctx.Err()
		case <-child.done:
			err = child.exitErr
		}
		if err != nil {
			return fmt.Errorf("Center exited without clean update handoff: %w", err)
		}
		var req installRequest
		if err = readControl(child.dir, "install.json", &req); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if req.Nonce != child.nonce || filepath.Base(req.StagedName) != req.StagedName || !strings.HasSuffix(req.StagedName, ".verified") {
			return errors.New("foreign or invalid update handoff")
		}
		candidate := filepath.Join(c.Data, "updates", req.StagedName)
		p, err := prepareActivation(req.Signed, c.Key, time.Now(), current, c.APIVersion, req.OfferID, c.Target, candidate)
		if err != nil {
			return fmt.Errorf("stopped child update rejected: %w", err)
		}
		// Acquiring/releasing the original application lock confirms the
		// known old instance no longer owns it. The installation lease
		// stays held across this stopped-only transaction and the restart.
		if err = confirmDataReleased(c.Data, c.Args[0]); err != nil {
			return err
		}
		manifest, err := Verify(req.Signed, c.Key, time.Now())
		if err != nil {
			return err
		}
		expected := Build{Commit: manifest.Commit, Time: manifest.CommitTime, Platform: p.offer.Artifact.Platform, Clean: true}
		if err = writeControl(filepath.Dir(pendingPath), filepath.Base(pendingPath), map[string]string{"offer_id": req.OfferID, "old_commit": current.Commit, "new_commit": expected.Commit, "control_dir": child.dir, "data": c.Data}); err != nil {
			return err
		}
		var next *managedProcess
		result, activationErr := activateStoppedData(ctx, p, c.Data, func() (bool, error) {
			next, err = launch(expected)
			if err != nil {
				return true, err
			}
			if err = next.awaitReady(ctx); err == nil {
				return false, nil
			}
			// No forced kill or rollback on ambiguous liveness. A candidate
			// awaiting its permit exits by itself; wait for positive proof.
			select {
			case <-next.done:
				if lockErr := confirmDataReleased(c.Data, c.Args[0]); lockErr != nil {
					return false, errors.Join(err, lockErr)
				}
				return true, err
			case <-time.After(childTimeout + time.Second):
				return false, err
			}
		})
		if err = writeControl(child.dir, "result.json", result); err != nil {
			return fmt.Errorf("cannot persist activation result: %w", err)
		}
		if activationErr != nil {
			if result.State != "rolled_back" && (result.State != "" || checkDigest(c.Target, p.incumbentSHA, maxArtifact) != nil) {
				return fmt.Errorf("activation stopped: %w", activationErr)
			}
			if c.Stderr != nil {
				fmt.Fprintln(c.Stderr, "activation did not complete; restarting verified original:", activationErr)
			}
			child, err = launch(current)
			if err != nil {
				return err
			}
			if err = child.awaitReady(ctx); err != nil {
				return err
			}
			if err = os.Remove(pendingPath); err != nil {
				return err
			}
			continue
		}
		if err = os.Remove(pendingPath); err != nil {
			return err
		}
		child, current = next, expected
	}
}

func confirmDataReleased(data, role string) error {
	name := "center.lock"
	if role == "runner" {
		name = "runner.lock"
	}
	unlock, err := filelock.Acquire(filepath.Join(data, name))
	if err != nil {
		return fmt.Errorf("managed data not confirmed released: %w", err)
	}
	unlock()
	return nil
}

func readInstalledBuild(path string) (Build, error) {
	f, err := openRegular(path)
	if err != nil {
		return Build{}, err
	}
	defer f.Close()
	info, err := buildinfo.Read(f)
	if err != nil {
		return Build{}, err
	}
	b := Build{}
	var goos, arch string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Commit = s.Value
		case "vcs.time":
			b.Time, _ = time.Parse(time.RFC3339, s.Value)
		case "GOOS":
			goos = s.Value
		case "GOARCH":
			arch = s.Value
		}
	}
	b.Platform = goos + "-" + arch
	b.Clean = revisionRE.MatchString(b.Commit) && !b.Time.IsZero() && matchesBuild(info, b.Commit, b.Time, b.Platform)
	if !b.Clean || ArtifactName(b.Platform) == "" {
		return Build{}, errors.New("target is not a verifiable supported Coordica build")
	}
	return b, nil
}

func launchManaged(c SupervisorConfig, root string, expected Build) (*managedProcess, error) {
	dir, err := os.MkdirTemp(root, "child-")
	if err != nil {
		return nil, err
	}
	if err = localfile.Protect(dir); err != nil {
		return nil, err
	}
	var bytes [32]byte
	if _, err = rand.Read(bytes[:]); err != nil {
		return nil, err
	}
	nonce := hex.EncodeToString(bytes[:])
	// Separate optional diagnostic file; older children strictly decode the
	// existing readiness receipts and must not receive extra receipt fields.
	if err = writeControl(dir, supervisorDiagnosticFile, supervisorDiagnostic{Nonce: nonce, Build: CurrentBuild(), Trust: launchTrust(c.Key)}); err != nil {
		return nil, err
	}
	// Separate capability receipt; old children and signed manifest formats
	// are unchanged. Only this verified parent advertises the stopped-data
	// backup/rollback protocol it actually implements.
	if err = writeControl(dir, preservationCapabilityFile, preservationSupervisor{Nonce: nonce, Protocol: preservationProtocol, StoppedBackupAndRollback: true}); err != nil {
		return nil, err
	}

	cmd := exec.Command(c.Target, c.Args...)
	cmd.Stdout, cmd.Stderr = c.Stdout, c.Stderr
	cmd.Env = managedEnvironment(os.Environ(), dir, nonce, c.Key)
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	m := &managedProcess{cmd: cmd, dir: dir, nonce: nonce, build: expected, done: make(chan struct{})}
	go func() { m.exitErr = cmd.Wait(); close(m.done) }()
	return m, nil
}
func managedEnvironment(env []string, dir, nonce string, key ed25519.PublicKey) []string {
	result := make([]string, 0, len(env)+2)
	for _, value := range env {
		key, _, _ := strings.Cut(value, "=")
		if strings.EqualFold(key, childControlEnv) || strings.EqualFold(key, childNonceEnv) || strings.EqualFold(key, "COORDICA_UPDATE_PUBLIC_KEY") {
			continue
		}
		result = append(result, value)
	}
	return append(result, childControlEnv+"="+dir, childNonceEnv+"="+nonce, "COORDICA_UPDATE_PUBLIC_KEY="+base64.StdEncoding.EncodeToString(key))
}

func (m *managedProcess) awaitReady(ctx context.Context) error {
	if err := m.awaitHandshake(ctx, "ready.json", "permit.json"); err != nil {
		return err
	}
	return m.awaitHandshake(ctx, "started.json", "active.json")
}
func (m *managedProcess) awaitHandshake(ctx context.Context, announce, permit string) error {
	limit, cancel := context.WithTimeout(ctx, childTimeout)
	defer cancel()
	for {
		var receipt childReceipt
		err := readControl(m.dir, announce, &receipt)
		if err == nil {
			if receipt.Nonce != m.nonce || receipt.PID != m.cmd.Process.Pid || receipt.Build.Commit != m.build.Commit ||
				!receipt.Build.Time.Equal(m.build.Time) || receipt.Build.Platform != m.build.Platform || !receipt.Build.Clean {
				return errors.New("child readiness identity mismatch")
			}
			// Avoid interpreting an exited process's stale ready file as live.
			select {
			case <-m.done:
				return errors.New("child exited before permit")
			default:
			}
			return writeControl(m.dir, permit, receipt)
		}
		if !waitingForReceipt(err) {
			return err
		}
		select {
		case <-m.done:
			return errors.New("child exited without readiness")
		case <-limit.Done():
			return limit.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func validManagedArguments(args []string, data string) bool {
	if len(args) < 3 || (args[0] != "serve" && args[0] != "runner") || args[1] != "--data" || args[2] != data {
		return false
	}
	for _, arg := range args[3:] {
		if arg == "--data" || arg == "-data" || strings.HasPrefix(arg, "--data=") || strings.HasPrefix(arg, "-data=") {
			return false
		}
	}
	return true
}

// GuardDedicatedInstallation prevents direct invocations after a dedicated
// installation has been enrolled with its local supervisor. Ordinary source
// installations without the marker retain their existing launch behavior.
func GuardDedicatedInstallation() (func(), error) {
	target, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if _, e := os.Lstat(target + ".update.pending"); !errors.Is(e, os.ErrNotExist) {
		return nil, errors.New("prior activation may be incomplete; inspect recovery evidence before launch")
	}
	marker := target + ".update.lock"
	if _, err = os.Lstat(marker); errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	} else if err != nil {
		return nil, err
	}
	unlock, err := filelock.Acquire(marker)
	if err != nil {
		return nil, fmt.Errorf("dedicated Coordica executable is owned by the update supervisor: %w", err)
	}
	return unlock, nil
}
