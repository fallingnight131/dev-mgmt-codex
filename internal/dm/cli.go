// Package dm implements the on-disk dev-mgmt protocol. Each CLI invocation owns
// the lock for its state changes. Long commands use a session lease instead.
package dm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
)

const Version = "0.18.0"

type Object = map[string]any
type empty struct{}
type confirmation struct {
	Confirm bool `json:"confirm"`
}
type handler func(*workspace, []byte) (any, error)

func command[T any](fn func(*workspace, T) (any, error)) handler {
	return func(w *workspace, data []byte) (any, error) {
		var v T
		if err := decode(data, &v); err != nil {
			return nil, err
		}
		return fn(w, v)
	}
}
func decode(data []byte, dst any) error {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
		return errors.New("需要一个 UTF-8 JSON 对象")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return fmt.Errorf("请求字段无效: %w", err)
	}
	return nil
}

var actions = map[string]handler{
	"build inspect":          command(inspectBuild),
	"build retire":           command(retireBuild),
	"cache budget":           command(cacheBudget),
	"cache review":           command(reviewCache),
	"cache inspect":          command(inspectCache),
	"cache register":         command(registerCache),
	"cache clean":            command(cleanCache),
	"cache recover":          command(recoverCache),
	"reconcile":              command(reconcile),
	"acceptance withdraw":    command(withdrawAcceptance),
	"acceptance concurrency": command(setConcurrency),
	"acceptance next":        command(nextInQueue),
	"acceptance finish":      command(finishAcceptance),
	"acceptance request":     command(requestAcceptance),
	"acceptance result":      command(resultAcceptance),
	"acceptance start":       command(beginAcceptance),
	"figure save":            command(saveFigure),
	"figure find":            command(findFigures),
	"figure show":            command(showFigure),
	"figure review":          command(reviewFigure),
	"figure maintain":        command(maintainFigures),
	"figure gallery":         command(gallery),
	"figure compare":         command(compareFigures),
	"figure cleanup":         command(cleanupFigures),
	"figure collect":         command(collectFigures),
	"figure inbox":           command(figureInbox),
	"figure dismiss":         command(dismissFigure),
	"artifact baseline":      command(setBaseline),
	"artifact cleanup":       command(cleanupArtifacts),
	"artifact compare":       command(compareAssets),
	"artifact deliver":       command(deliver),
	"artifact keep":          command(keepAsset),
	"artifact list":          command(listAssets),
	"artifact save":          command(saveArtifact),
	"conflict list":          command(listConflicts),
	"conflict report":        command(reportConflict),
	"conflict resolve":       command(resolveConflict),
	"doctor":                 command(doctor),
	"doctor hooks":           command(doctorHooks),
	"experiment close":       command(experimentClose),
	"experiment create":      command(experimentCreate),
	"forge issue":            command(forgeIssue),
	"forge review":           command(forgeReview),
	"git bind":               command(bindRemote),
	"git commit":             command(gitCommit),
	"git commit-record":      command(gitCommitRecord),
	"git fetch":              command(gitFetch),
	"git review-secrets":     command(reviewSecrets),
	"git inspect-commit":     command(inspectCommit),
	"git precommit":          command(precommit),
	"git push":               command(gitPush),
	"git reviews":            command(listReviews),
	"git review":             command(recordReview),
	"git sync":               command(gitSync),
	"git sync-plan":          command(gitSyncPlan),
	"git sync-resume":        command(gitSyncResume),
	"identity add":           command(addIdentity),
	"identity list":          command(listIdentities),
	"identity use":           command(useIdentity),
	"init apply":             command(applyInit),
	"init plan":              command(planInit),
	"init sessions":          command(initSessions),
	"init recover":           command(recoverRoot),
	"init runtime":           command(resolveRuntime),
	"issue draft":            command(issueDraft),
	"issue link":             command(linkIssue),
	"issue list":             command(listIssues),
	"issue put":              command(putIssue),
	"issue route":            command(routeIssue),
	"issue show":             command(showIssue),
	"memory ack":             command(ackMemory),
	"memory put":             command(remember),
	"memory read":            command(recall),
	"ops apply":              command(applyOperations),
	"ops discover":           command(discoverRuntime),
	"ops choose":             command(chooseRuntime),
	"ops migrate":            command(migrateOperations),
	"ops inspect":            command(inspectOps),
	"ops plan":               command(planOperations),
	"ops entry":              command(serviceEntry),
	"ops resolve":            command(resolveOperations),
	"ops hold":               command(holdInstance),
	"ops recover":            command(recoverInstances),
	"ops route":              command(routeOperations),
	"ops trust":              command(trustOps),
	"preview prune":          command(prunePreviews),
	"preview stop":           command(stopWatch),
	"preview watch":          command(watchPreview),
	"repo inspect":           command(inspectRepo),
	"research find":          command(findResearch),
	"research write":         command(research),
	"rotation check":         command(checkRotation),
	"rotation decide":        command(decideRotation),
	"rotation defer":         command(decideRotation),
	"rotation prepare":       command(prepareRotation),
	"rotation assign":        command(assignRotation),
	"rotation show":          command(showRotation),
	"rotation accept":        command(acceptRotation),
	"rotation recover":       command(recoverRotation),
	"rotation cancel":        command(cancelRotation),
	"rotation archive":       command(archiveRotation),
	"secret check":           command(checkSecret),
	"secret put":             command(putSecret),
	"session bind":           command(bindSession),
	"session history":        command(historySession),
	"session receipt":        command(messageReceipt),
	"session record":         command(recordMessage),
	"session transfer":       command(transfer),
	"status":                 command(status),
	"task add":               command(addRepos),
	"task adopt":             command(adoptTask),
	"task allocate":          command(reserveTask),
	"task archived":          command(archiveFinish),
	"task attached":          command(attached),
	"task close":             command(finishTask),
	"task checkpoint":        command(taskCheckpoint),
	"task finish-status":     command(finishStatus),
	"task context":           command(contextChanges),
	"task prune-remote":      command(retireRemote),
	"task create":            command(createTask),
	"task handoff":           command(handoffTask),
	"task park":              command(parkTree),
	"task plan":              command(planTask),
	"task sources":           command(taskSources),
	"task dependency":        command(taskDependency),
	"task link":              command(linkTask),
	"task progress":          command(progress),
	"task recover":           command(recoverTask),
	"task recovery":          command(recoveryStatus),
	"task remove":            command(removeRepo),
	"task repair":            command(repairTask),
	"task result":            command(publishResult),
	"task results":           command(findResults),
	"task resume":            command(resumeTree),
	"task show":              command(showTask),
	"task snapshot":          command(snapshotTask),
	"workspace env":          command(workspaceEnv),
	"workspace upgrade":      command(upgradeWorkspace),
	"status brief":           command(briefChanges),
	"workspace audit":        command(workspaceAudit),
}

func Main(args []string, stdin io.Reader, out io.Writer) int {
	if len(args) == 1 && args[0] == "hook" {
		if json.NewEncoder(out).Encode(hookOutput(stdin)) != nil {
			return 1
		}
		return 0
	}
	var result any
	var err error
	exit := 0
	if i := runIndex(args); i >= 0 {
		result, exit, err = runCommand(append(slices.Clone(args[:i]), args[i+1:]...))
	} else {
		result, err = execute(args, stdin)
	}
	resp := Object{"ok": err == nil, "version": Version}
	if result != nil {
		resp["data"] = result
	}
	if err != nil {
		resp["error"] = err.Error()
		if advice := nextStep(err); advice != nil {
			resp["recovery"] = advice
		}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if enc.Encode(resp) != nil || err != nil && exit == 0 {
		return 1
	}
	return exit
}
func execute(args []string, stdin io.Reader) (any, error) {
	var root string
	session := os.Getenv("CODEX_THREAD_ID")
	var data []byte
	fromStdin := false
	var words []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--root", "--session", "--json", "--input":
			i++
			if i == len(args) {
				return nil, fmt.Errorf("%s 缺少参数", a)
			}
			arg := args[i]
			switch a {
			case "--root":
				root = arg
			case "--session":
				session = arg
			default:
				if data != nil {
					return nil, errors.New("只支持一份输入")
				}
				if a == "--json" {
					data = []byte(arg)
					continue
				}
				fromStdin = arg == "-"
				if arg != "-" {
					file, err := os.Open(arg)
					if err != nil {
						return nil, err
					}
					defer file.Close()
					stdin = file
				}
				var err error
				data, err = io.ReadAll(io.LimitReader(stdin, 8<<20+1))
				if err != nil {
					return nil, err
				}
			}
		case "--version", "version":
			return Version, nil
		case "--help", "-h", "help":
			names := []string{"run"}
			for k := range actions {
				names = append(names, k)
			}
			sort.Strings(names)
			return Object{"usage": "dev-mgmt [--root PATH] [--session ID] GROUP [ACTION] [--input FILE|- | --json OBJECT]", "run": runUsage, "commands": names}, nil
		default:
			words = append(words, a)
		}
	}
	if len(data) > 8<<20 {
		return nil, errors.New("输入超过 8 MiB")
	}
	if data == nil {
		data = []byte("{}")
	}
	name := strings.Join(words, " ")
	if name == "figure collect" && !fromStdin {
		return nil, errors.New("历史片段只接受 --input -")
	}
	if name == "secret put" && !fromStdin {
		return nil, errors.New("请从本机输入秘密，只接受 --input -")
	}
	f, ok := actions[name]
	if !ok {
		return nil, errors.New("未知命令，请运行 dev-mgmt --help")
	}
	w, err := locateWorkspace(root, session)
	if err != nil {
		return nil, err
	}
	if slices.Contains([]string{"doctor", "doctor hooks", "init plan", "repo inspect", "identity add", "identity list", "preview watch"}, name) {
		return f(w, data)
	}
	if name != "init apply" && name != "init recover" && !w.initialized() {
		return nil, errors.New("NOT_INITIALIZED 请先运行 init plan")
	}
	if name == "status" {
		return f(w, data)
	}
	if name == "init recover" && !exists(filepath.Join(w.Root, meta, rootCheckpoint)) {
		return nil, errors.New("没有根仓库恢复记录，请先执行 init plan")
	}
	// An incomplete choice must not even create a workspace lock directory.
	// Recheck the plan under the workspace lock before the first mutation.
	if name == "init apply" && !w.initialized() {
		var a initArgs
		if err = decode(data, &a); err != nil {
			return nil, err
		}
		if _, err = w.confirmInit(a); err != nil {
			return nil, err
		}
	}
	unlock, err := w.lock("workspace")
	if err != nil {
		return nil, err
	}
	unlock = sync.OnceFunc(unlock)
	defer func() { unlock() }()
	if w.initialized() {
		if err = w.guardRotation(name); err != nil {
			return nil, err
		}
	}
	if name == "init recover" || name == "init apply" {
		barrier, e := w.lock("mutation")
		if e != nil {
			return nil, e
		}
		defer barrier()
	}
	if name == "init recover" {
		return f(w, data)
	}
	if name != "init apply" {
		ch, e := w.rootChange()
		if e != nil {
			return nil, e
		}
		if ch.State == "moving" {
			return nil, errors.New("ROOT_RECOVERY_REQUIRED 请先处理根仓库迁移中断")
		}
	}
	if name != "init apply" {
		if err = w.readConfig(); err != nil {
			return nil, err
		}
	}
	if name == "cache inspect" {
		unlock() // Only an explicit path requests a potentially large, advisory scan.
		return f(w, data)
	}
	if name == "workspace audit" {
		var a auditArgs
		if e := decode(data, &a); e != nil {
			return nil, e
		}
		if !a.Baseline {
			unlock()
		}
		return workspaceAudit(w, a)
	}
	if w.Config.Acceptance.Max > 1 && name != "init apply" {
		release, e := w.claimResources(name, data, &unlock)
		if e != nil {
			return nil, e
		}
		defer release()
	}
	var pending error
	if slices.Contains([]string{"status brief", "rotation check", "rotation decide", "rotation prepare", "rotation accept", "rotation archive", "figure inbox", "figure save", "task close", "task archived", "session history"}, name) && member(w) == nil {
		pending = w.replayHooks(0)
		if pending != nil && name != "status brief" && name != "figure inbox" {
			return nil, pending
		}
	}
	result, err := f(w, data)
	if info, ok := result.(Object); ok && pending != nil && err == nil {
		info["event_error"] = pending.Error()
	}
	// Figure lookups validate against current evidence. Projection refresh is explicit.
	return result, err
}

func approval(b bool) error {
	if !b {
		return errors.New("REQUIRES_CONFIRMATION 先核对用户指令和本次范围，获得授权后再传 confirm=true")
	}
	return nil
}
func stale(want, have int) error {
	if want != have {
		return fmt.Errorf("STALE_REVISION 当前修订号为 %d，请重新读取", have)
	}
	return nil
}

func locateWorkspace(root, session string) (*workspace, error) {
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		root = cwd
		for p := cwd; p != filepath.Dir(p); p = filepath.Dir(p) {
			if exists(filepath.Join(p, meta, "workspace.yaml")) {
				root = p
				break
			}
		}
	}
	return openWorkspace(root, session)
}
