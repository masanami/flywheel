package flow

// approve は、人が決める関門（input 型・decider: human。resume では解けない）を解く口。本人確認は 2 通り:
// 端末で人に確かめる（Approve）か、flywheel の保留へのオーナーの回答（ApproveByOwnerAnswer。回答は呼び出し元が
// ストアから読んで渡す）。どちらも engine の approve の役で解き、記録の経路で区別する。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
)

// launchFile は、run を進める claude の起動の設定を残す、run のディレクトリのファイル。
const launchFile = "launch.json"

// launchSettings は start・resume が受けた起動の設定。端末からの approve は受けないので、これを引き継ぐ。
type launchSettings struct {
	PermissionMode string `json:"permission_mode,omitempty"`
	DelegatedRun   string `json:"delegated_run,omitempty"`
}

// launchModes は、記録から引き継いでよい権限モード。
var launchModes = []string{"default", "acceptEdits", "auto"}

// saveLaunch は l の空でない値を記録へ重ねる（両方が空なら何も書かない）。
func saveLaunch(run *runstate.Run, l launchSettings) error {
	if l.PermissionMode == "" && l.DelegatedRun == "" {
		return nil
	}
	cur := loadLaunch(run)
	if l.PermissionMode != "" {
		cur.PermissionMode = l.PermissionMode
	}
	if l.DelegatedRun != "" {
		cur.DelegatedRun = l.DelegatedRun
	}
	b, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(run.Dir, launchFile), append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("起動の設定を記録できない: %w", err)
	}
	return nil
}

// loadLaunch は記録した起動の設定を返す。無い・読めない・範囲の外の権限モードは空にする。
func loadLaunch(run *runstate.Run) launchSettings {
	var l launchSettings
	data, err := os.ReadFile(filepath.Join(run.Dir, launchFile))
	if err != nil || json.Unmarshal(data, &l) != nil {
		return launchSettings{}
	}
	if !slices.Contains(launchModes, l.PermissionMode) {
		l.PermissionMode = ""
	}
	return l
}

// ApproveOptions は Approve・ApproveByOwnerAnswer に渡すもの。
type ApproveOptions struct {
	ID   string
	Unit string
	// Input・Note は端末からの承認の値（ApproveByOwnerAnswer は使わず、OwnerAnswer の値を使う）。
	Input    string
	HasInput bool
	Note     string
	HasNote  bool
	// PermissionMode・DelegatedRun は、続きを進める claude の起動の設定（空なら run に記録した値）。
	PermissionMode string
	DelegatedRun   string
	// Confirm は端末での本人確認（Approve だけが使う）。summary を見せ、expected の入力を求めて、確認した利用者名を返す。
	Confirm func(summary, expected string) (string, error)
	// GateOpenedAt は、ApproveBySupervisorAction だけが使う、SV が見た関門が開いた時刻（契約の requested_action.gate_opened_at）。
	// 空でなければ、いま待っている関門の開いた時刻と同じときだけ解く（SV が判断する間に別の関門に替わっていたら解かない）。
	GateOpenedAt string
}

// OwnerAnswer は、関門を写した flywheel の保留へのオーナーの回答。
type OwnerAnswer struct {
	HoldID string
	Input  string
	Note   string
	// By は回答した者。
	By string
	// RaisedAt は保留を立てた時刻。これより後に開いた関門は、オーナーが見ていないので解かない。
	RaisedAt time.Time
}

// approval は approve の 2 つの口に共通の準備の結果。
type approval struct {
	run    *runstate.Run
	st     *runstate.State
	eng    *engine.Engine
	plugin Plugin
	launch launchSettings
}

func prepareApproval(env Env, o ApproveOptions) (*approval, error) {
	run, err := openRun(env, o.ID)
	if err != nil {
		return nil, err
	}
	st, _, err := run.Load()
	if err != nil {
		return nil, err
	}
	if runstate.Terminal(st.Status) {
		return nil, fmt.Errorf("run %s already ended as %s; nothing to approve", st.RunID, st.Status)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		return nil, err
	}
	eng, err := reopen(run, st)
	if err != nil {
		return nil, err
	}
	tools(eng, env, st)
	launch := loadLaunch(run)
	if o.PermissionMode != "" {
		launch.PermissionMode = o.PermissionMode
	}
	if o.DelegatedRun != "" {
		launch.DelegatedRun = o.DelegatedRun
	}
	if launch.PermissionMode == "" {
		return nil, fmt.Errorf("run %s has no recorded permission mode; add --permission-mode <%s>", st.RunID, strings.Join(launchModes, "|"))
	}
	if launch.DelegatedRun == "" {
		// 目印の無い claude は flywheel のコマンドを実行できるので、必ず付ける。
		launch.DelegatedRun = st.RunID
	}
	eng.PermissionMode, eng.DelegatedRun = launch.PermissionMode, launch.DelegatedRun
	return &approval{run: run, st: st, eng: eng, plugin: plugin, launch: launch}, nil
}

// humanGate は req がいま解ける、人が決める関門を返す（状態は変えない）。
func (a *approval) humanGate(req engine.Resolution) (*runstate.Unit, error) {
	u, err := a.eng.CheckResolution(a.st, req)
	if err != nil {
		return nil, err
	}
	if !u.Gate.RequiresTTY {
		return nil, fmt.Errorf("gate %s is not decided by a human from a terminal; answer it with flywheel flow resume", u.Gate.Gate)
	}
	return u, nil
}

// contractOutput は run の状態を読み直して契約の JSON を出し、code で終わる関数を返す。
func contractOutput(env Env, run *runstate.Run) func(note string, code int) int {
	return func(note string, code int) int {
		st, _, err := run.Load()
		if err != nil {
			id := run.ID
			return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
		}
		return writeContractExit(env, contractFromView(newView(st), note), code)
	}
}

// resolveAndAdvance はランナーのロックを取り、関門を解いて続きを切り離した runner に渡す。
func (a *approval) resolveAndAdvance(env Env, req engine.Resolution, out func(string, int) int, lockedCode int, onResolved func()) int {
	lock, err := a.run.RunnerLock()
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return out(err.Error(), lockedCode)
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			lock()
		}
	}
	defer unlock()
	return advance(env, a.run, a.eng, req, a.plugin, a.launch, unlock, out, onResolved)
}

// Approve は、端末で本人確認して、人が決める関門を解く。本人確認の失敗は error で返す（何も記録しない）。それ以外の
// 理由で解けないときは、理由を標準エラーに出して 0 でない終了コードを返す。解けたら契約の JSON を出す。
func Approve(env Env, o ApproveOptions) (int, error) {
	env = env.withDefaults()
	fail := func(err error) (int, error) {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed, nil
	}
	if o.Confirm == nil {
		return ExitFailed, errors.New("flow: approve needs a confirmation")
	}
	a, err := prepareApproval(env, o)
	if err != nil {
		return fail(err)
	}
	req := engine.Resolution{Unit: o.Unit, Input: o.Input, HasInput: o.HasInput, Note: o.Note, HasNote: o.HasNote,
		Actor: "approve", Channel: "tty"}
	u, err := a.humanGate(req)
	if err != nil {
		return fail(err)
	}
	g := u.Gate
	var s strings.Builder
	fmt.Fprintf(&s, "flow の実行 %s の関門を解く\n単位: %s\n関門: %s\n求められた操作: %s\n", a.st.RunID, u.Key, g.Gate, g.RequestedAction)
	if g.Detail != "" {
		fmt.Fprintf(&s, "詳細: %s\n", g.Detail)
	}
	fmt.Fprintf(&s, "選んだもの: %s（選べるもの: %s）", o.Input, strings.Join(g.Inputs, "|"))
	if o.HasNote {
		fmt.Fprintf(&s, "\n添え書き: %s", o.Note)
	}
	user, err := o.Confirm(s.String(), a.st.RunID)
	if err != nil {
		return ExitFailed, err
	}
	// 確認を待つ間に同じ関門が開き直していたら、見せた内容と違うので解かない。
	req.User, req.GateOpenedAt = user, g.OpenedAt
	return a.resolveAndAdvance(env, req, contractOutput(env, a.run), ExitFailed, nil), nil
}

// SupervisorGateAnswer は、任せるモードの SV の答え（flywheel の対処の記録）。呼び出し元がストアから読んで渡す。
type SupervisorGateAnswer struct {
	// ActionID は対処の記録の ID（10 進の整数）。
	ActionID string
	Input    string
	Note     string
	// RecordedAt は対処の記録を書いた時刻。これより後に開いた関門は、SV が見ていないので解かない。
	RecordedAt time.Time
}

// ApproveBySupervisorAction は、任せるモードの SV の答え（対処の記録）で、人あてのゲートのうち定義が delegate_inputs で
// 任せた入力だけを解く。core が契約のコマンドとして呼ぶ経路なので、解けないときも状態を変えずに、理由を summary に入れた
// 契約の JSON（gate_resolved: false）を出して 0 で終わる。refusal が空でなければ、ストアの読み取りが断ったので、そのまま断る
// （ans は nil）。回答した者は照らさない（対処の記録の行であること自体が SV の判断の印）。
func ApproveBySupervisorAction(env Env, o ApproveOptions, ans *SupervisorGateAnswer, refusal string) int {
	env = env.withDefaults()
	run, err := openRun(env, o.ID)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		id := o.ID
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	resolved := false
	out := func(note string, code int) int {
		st, _, lerr := run.Load()
		if lerr != nil {
			id := run.ID
			return writeContract(env.Stdout, env.Stderr, failedDoc(&id, lerr.Error()))
		}
		d := contractFromView(newView(st), note)
		d.GateResolved = &resolved
		return writeContractExit(env, d, code)
	}
	refuse := func(err error) int {
		msg := fmt.Sprintf("the supervisor's answer was not applied: %v", err)
		logf(env.Stderr, "flywheel flow: %s\n", msg)
		return out(msg, ExitOK)
	}
	if refusal != "" || ans == nil {
		if refusal == "" {
			refusal = "no supervisor action"
		}
		return refuse(errors.New(refusal))
	}
	a, err := prepareApproval(env, o)
	if err != nil {
		return refuse(err)
	}
	req := engine.Resolution{Unit: o.Unit, Input: ans.Input, HasInput: true, Note: ans.Note, HasNote: ans.Note != "",
		Actor: "approve", User: "supervisor_action:" + ans.ActionID, Channel: runstate.ChannelSupervisor}
	u, err := a.humanGate(req)
	if err != nil {
		return refuse(err)
	}
	if !slices.Contains(u.Gate.DelegateInputs, ans.Input) {
		return refuse(fmt.Errorf("gate %s does not delegate input %q to the supervisor", u.Gate.Gate, ans.Input))
	}
	if o.GateOpenedAt != "" && o.GateOpenedAt != u.Gate.OpenedAt {
		return refuse(fmt.Errorf("gate %s is not the gate the supervisor looked at (it opened at %s, not %s)", u.Gate.Gate, u.Gate.OpenedAt, o.GateOpenedAt))
	}
	opened, err := time.Parse(time.RFC3339Nano, u.Gate.OpenedAt)
	if err != nil {
		return refuse(fmt.Errorf("cannot read when gate %s opened: %w", u.Gate.Gate, err))
	}
	// 対処の記録の時刻はミリ秒までなので、同じ桁にそろえて比べる。
	if opened.Truncate(time.Millisecond).After(ans.RecordedAt) {
		return refuse(fmt.Errorf("gate %s opened after the supervisor's answer was recorded, so the supervisor has not seen it", u.Gate.Gate))
	}
	req.GateOpenedAt = u.Gate.OpenedAt
	// 解けたと出すのは、関門の解決を記録できたときだけ。記録した後に続きの切り離しが失敗しても解決は残るので、解けたと出し、
	// 終了コードは 0 にする（理由は summary に入る。失敗で終えると、呼び出し元は答えが効いたことを見失う）。
	return a.resolveAndAdvance(env, req, func(note string, code int) int {
		if resolved && code == ExitFailed {
			code = ExitOK
		}
		return out(note, code)
	}, ExitOK, func() { resolved = true })
}

// ApproveByOwnerAnswer は、flywheel の保留へのオーナーの回答で、人が決める関門を解く。core が契約のコマンドとして呼ぶ
// 経路なので、解けないときも状態を変えずに、理由を summary に入れた契約の JSON を出して 0 で終わる。
func ApproveByOwnerAnswer(env Env, o ApproveOptions, ans OwnerAnswer) int {
	env = env.withDefaults()
	run, err := openRun(env, o.ID)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		id := o.ID
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	out := contractOutput(env, run)
	refuse := func(err error) int {
		msg := fmt.Sprintf("the owner's answer on hold %s was not applied: %v", ans.HoldID, err)
		logf(env.Stderr, "flywheel flow: %s\n", msg)
		return out(msg, ExitOK)
	}
	a, err := prepareApproval(env, o)
	if err != nil {
		return refuse(err)
	}
	req := engine.Resolution{Unit: o.Unit, Input: ans.Input, HasInput: true, Note: ans.Note, HasNote: ans.Note != "",
		Actor: "approve", User: ans.By, Channel: runstate.ChannelOwnerHold}
	u, err := engine.PickUnit(a.st, o.Unit)
	if err != nil {
		return refuse(err)
	}
	if !req.HasNote && a.eng.NoteRequired(u, ans.Input) {
		// 画面の回答は添え書きを持てない。次の段へ渡す添え書きは、回答の出どころと選んだものにする。
		req.Note = fmt.Sprintf("オーナーが flywheel の保留 %s への回答で %s を選んだ（添え書きは無い）。", ans.HoldID, ans.Input)
		req.HasNote = true
	}
	if u, err = a.humanGate(req); err != nil {
		return refuse(err)
	}
	opened, err := time.Parse(time.RFC3339Nano, u.Gate.OpenedAt)
	if err != nil {
		return refuse(fmt.Errorf("cannot read when gate %s opened: %w", u.Gate.Gate, err))
	}
	// 保留を立てた時刻はミリ秒までなので、同じ桁にそろえて比べる。
	if opened.Truncate(time.Millisecond).After(ans.RaisedAt) {
		return refuse(fmt.Errorf("gate %s opened after the hold was raised, so the owner has not seen it", u.Gate.Gate))
	}
	req.GateOpenedAt = u.Gate.OpenedAt
	return a.resolveAndAdvance(env, req, out, ExitOK, nil)
}
