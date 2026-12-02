package review

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// hostOnlyActions write what belongs to the host: the Library, skills,
// benchmarks, the checks folder, host settings and reviewed files, or end the
// session. Each starts with c.hostOnly.
var hostOnlyActions = strings.Fields(`
	SaveWelcome SkipWelcome
	AddBenchmarkCase ApproveAndEnd CopyCheckToUserFolder CreateBenchmark CreateSkill
	DismissLearned DismissPastReviews DismissSkillNotice DismissSkillScope EndSession
	ForgetImport HideShortcut ImportSkill LabelJudgment LearningAction Quit ReadPastReviews
	RegenerateSkill RestoreRuleVersion RestoreSkillVersion RestoreVersion RunBenchmark
	SaveLearning ShowShortcut ToggleAgentPointers ToggleAutoAccept ToggleAutoLearn
	ToggleCheckEnabled TrustVale UndoLearned
`)

// teammateActions are every other action: they change this tab, the shared
// review, or the person's own files (person.go).
var teammateActions = strings.Fields(`
	AcceptRipple AcceptSuggestion AddComment AnswerQuestion AnswerQuestionOther
	BenchmarksUpdated CancelReply ChangeQuestionAnswers ChecksUpdated ClearFlash
	ClearSelection ClearSuggestionDecision CloseFiles CloseMoreMenu ClosePreviewCard
	CloseQuestionOther CloseSearch CloseTOC CommentsChanged CursorDown CursorUp
	CycleScheme CycleTheme DeleteComment DiffSinceLook DiffVersion DismissAllFindings
	DismissFinding DismissNav DismissResolveUndo DismissSinceLook DismissUndo EditComment
	EditLearning EndWalkthrough EnqueueComment ExitVersionView ExpandCheck ExpandSkill
	FocusComment FocusHTMLBlock HideComment HideFinding HideQuestion HideSuggestion
	HideSuggestionGroup JumpToAnchor JumpToComment JumpToFinding JumpToQuestion
	JumpToQuizLine JumpToReadFrontier JumpToSearchResult JumpToSuggestion LibraryUpdated
	LLMStatusChanged Mount NavigateToHeading NavNext NavPrev NextFile OnConnect
	OpenAnnotations OpenChecks OpenFileComment OpenPastReviews OpenQuestionOther
	OpenReply OpenSearch OpenShortcutLibrary OpenTOC PickQuestionOption PostReply PrevFile
	QuestionStepTo QueueAllFindings QueueFinding QueueJudgment RaiseBox ReanchorComment
	ReenqueueComment RefreshDiff RejectRipple RejectSuggestion ReportViewport RequestExplain
	RequestQuiz RequestRevert ResolveAll RestoreAllDismissed RestoreDismissed ResumeAgent
	RetakeQuiz RevealMechanical ReviewLearned RunJudges SaveDraft SaveReplyDraft
	SelectBlock SelectCheck SelectFile SelectImageArea SelectLine SelectRegion SelectText
	SendQuestionAnswers SetBase SetChecksFilter SetChecksKind SetChecksQuery SetChecksSource
	SetCommentFilter SetEditor SetFileFilter SetFileViewMode SetHTMLView SetLearnFilter
	SetLibraryTab SetMarkdownView SetNavKind SetProxyURL SetSearchQuery SetUnderstandTab
	SetURLHash ShowHiddenFindings ShowHiddenSuggestions ShowMoreShortcutChips ShowQuestion
	StartWalkthrough StepFinding ToggleAgentPause ToggleAnnotations ToggleBootStore
	ToggleBoxes ToggleCheckStrip ToggleCommentList ToggleDrawerOrder ToggleFiles
	ToggleFileScope ToggleFileView ToggleFocusMode ToggleFoldMechanical ToggleHideWhitespace
	ToggleIgnoreVerdict ToggleKeyboardHelp ToggleLibrary ToggleLiveView ToggleMarks
	ToggleMoreMenu TogglePassingGroups ToggleQuestionResolved ToggleQueueScope ToggleRawHTML
	ToggleRawMarkdown ToggleRegionSelect ToggleResolved ToggleRow ToggleSearchScope
	ToggleShowResolved ToggleSuggestions ToggleTOC ToggleUnderstand ToggleViewed
	UndoDelete UndoResolveAll UnfocusAnnotation UnhideAllResolved UnhideSuggestions
	UseShortcut ViewVersion WalkNext WalkPrev
`)

// Every action the page can call is listed once, and each host-only one
// refuses a teammate before it does anything. livetemplate has no hook before
// an action runs, so this test is where the rule lives: a new action fails it
// until someone decides who may call it.
func TestActions_HostOnly(t *testing.T) {
	sig := reflect.TypeOf((*PrereviewController)(nil).Mount)
	listed := map[string]int{}
	for _, n := range append(slices.Clone(hostOnlyActions), teammateActions...) {
		listed[n]++
	}
	dir := t.TempDir()
	c := &PrereviewController{Owner: "ravi", CSVPath: filepath.Join(dir, "comments.csv"), RepoPath: dir,
		LibraryDir: filepath.Join(dir, "library"), ChecksDir: filepath.Join(dir, "checks")}
	v := reflect.ValueOf(c)
	seen := map[string]bool{}
	for i := 0; i < v.NumMethod(); i++ {
		m, name := v.Method(i), v.Type().Method(i).Name
		if m.Type() != sig {
			continue
		}
		seen[name] = true
		switch listed[name] {
		case 0:
			t.Errorf("%s isn't listed: add it to hostOnlyActions or teammateActions", name)
		case 1:
		default:
			t.Errorf("%s is listed twice", name)
		}
	}
	for n := range listed {
		if !seen[n] {
			t.Errorf("%s is listed but isn't an action", n)
		}
	}
	for _, name := range hostOnlyActions {
		t.Run(name, func(t *testing.T) {
			if err := callAsTeammate(v.MethodByName(name)); !errors.Is(err, errHostOnly) {
				t.Errorf("a teammate's %s: %v, want errHostOnly", name, err)
			}
		})
	}
}

// callAsTeammate runs an action as sara, who isn't the owner. A panic means the
// action did work before checking who called it.
func callAsTeammate(m reflect.Value) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panicked before refusing: %v", r)
		}
	}()
	ctx := livetemplate.NewContext(context.TODO(), "action", map[string]interface{}{})
	out := m.Call([]reflect.Value{reflect.ValueOf(PrereviewState{Person: "sara"}), reflect.ValueOf(ctx)})
	err, _ = out[1].Interface().(error)
	return err
}
