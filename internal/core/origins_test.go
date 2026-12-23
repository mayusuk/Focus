package core

import (
	"testing"

	"github.com/mayusuk/focus/internal/store"
)

// TestSessionsOfBothOrigins runs the tests of what a developer does with a
// session for one they dispatched and for one a workflow started, which must
// behave alike (US14.1).
func TestSessionsOfBothOrigins(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		// steer_test.go
		{"ReplyToABlockedSession", testReplyToABlockedSession},
		{"ReplyToALimitOrUnclearSession", testReplyToALimitOrUnclearSession},
		{"FollowUpNeedsTheFinishSignalAgain", testFollowUpNeedsTheFinishSignalAgain},
		{"Stop", testStop},
		{"StopReleasesHeldRequests", testStopReleasesHeldRequests},
		{"StopASessionThatAlreadyExited", testStopASessionThatAlreadyExited},
		{"StopKeepsTheFlagWhenTheHostFails", testStopKeepsTheFlagWhenTheHostFails},
		{"MarkDone", testMarkDone},
		{"SendFailedCheck", testSendFailedCheck},
		{"SendFailedCheckRefusals", testSendFailedCheckRefusals},
		{"SendFailedCheckLogNotReady", testSendFailedCheckLogNotReady},
		{"SendFailedCheckWithoutACodeHost", testSendFailedCheckWithoutACodeHost},
		{"PromptRefusals", testPromptRefusals},
		{"ReplyWhenThePasteFails", testReplyWhenThePasteFails},
		{"ApproveAndDeny", testApproveAndDeny},
		{"AnswersToARequestNoLongerWaiting", testAnswersToARequestNoLongerWaiting},
		// attach_test.go
		{"AttachReleasesHeldRequestsFirst", testAttachReleasesHeldRequestsFirst},
		{"AttachWithNothingHeld", testAttachWithNothingHeld},
		{"AttachReturnsTheHostsError", testAttachReturnsTheHostsError},
		{"AttachRefusals", testAttachRefusals},
		{"CheckAttach", testCheckAttach},
		// capture_test.go
		{"Capture", testCapture},
		// permission_test.go
		{"PermissionIsHeldAndAnswered", testPermissionIsHeldAndAnswered},
		{"PermissionWithoutOtherChoices", testPermissionWithoutOtherChoices},
		{"PermissionRefusesADuplicateRequest", testPermissionRefusesADuplicateRequest},
		{"AnswerRefusesWhatIsNotWaiting", testAnswerRefusesWhatIsNotWaiting},
		{"HoldSurvivesWithoutAnAnswer", testHoldSurvivesWithoutAnAnswer},
		{"HoldReleasesItself", testHoldReleasesItself},
		{"AnswerRacingTheDeadline", testAnswerRacingTheDeadline},
		{"TwoAnswersRace", testTwoAnswersRace},
		{"TwoRequestsHeldAtOnce", testTwoRequestsHeldAtOnce},
		{"ReleaseLetsEveryHeldRequestGo", testReleaseLetsEveryHeldRequestGo},
		{"AnsweredInTheAgentsDialog", testAnsweredInTheAgentsDialog},
		{"AHeldRowOutlivedByTheTurn", testAHeldRowOutlivedByTheTurn},
		{"WaitForARequestThatIsGone", testWaitForARequestThatIsGone},
		{"WaitRetriesAFailedRead", testWaitRetriesAFailedRead},
		// lifecycle_test.go
		{"Archive", testArchive},
		{"ArchiveWithAClosedTicket", testArchiveWithAClosedTicket},
		{"TicketOfTwoSessionsReturnsAfterBoth", testTicketOfTwoSessionsReturnsAfterBoth},
		{"ArchiveWhenTheAgentCantBeStopped", testArchiveWhenTheAgentCantBeStopped},
		{"LifecycleRefusesASessionElsewhere", testLifecycleRefusesASessionElsewhere},
		{"AgentRuns", testAgentRuns},
		{"RemoveStepsFailing", testRemoveStepsFailing},
		{"RemoveWhenTheRowCantBeDeleted", testRemoveWhenTheRowCantBeDeleted},
		{"RemoveWithoutAWorktree", testRemoveWithoutAWorktree},
		{"RemoveWhenTheRepositoryMoved", testRemoveWhenTheRepositoryMoved},
		{"TwoRemovesAtOnce", testTwoRemovesAtOnce},
		{"CleanUp", testCleanUp},
		{"CleanUpOfAStoppedSession", testCleanUpOfAStoppedSession},
		{"CleanUpAfterACleanExit", testCleanUpAfterACleanExit},
		{"CleanUpFailingFinishesOnASecondTry", testCleanUpFailingFinishesOnASecondTry},
		{"RemoveRefusesUncommittedWork", testRemoveRefusesUncommittedWork},
		{"RemoveRefusesWhatTheAgentWritesWhileItStops", testRemoveRefusesWhatTheAgentWritesWhileItStops},
		{"RemoveUnpushedCommits", testRemoveUnpushedCommits},
		{"ArchiveWaitsForADispatch", testArchiveWaitsForADispatch},
		// resume_test.go
		{"Resume", testResume},
		{"ResumeHintEndsWithTheAgentsFirstEvent", testResumeHintEndsWithTheAgentsFirstEvent},
		{"ResumeWithAPromptNeedsTheFinishSignalAgain", testResumeWithAPromptNeedsTheFinishSignalAgain},
		{"ResumeAfterATurnCutShortKeepsThePushedHead", testResumeAfterATurnCutShortKeepsThePushedHead},
		{"ResumeClearsMarkedDone", testResumeClearsMarkedDone},
		{"ResumeRefusals", testResumeRefusals},
		{"ResumeAfterAnEarlierPromptsConversation", testResumeAfterAnEarlierPromptsConversation},
		{"StartOver", testStartOver},
		{"TwoResumesStartOneAgent", testTwoResumesStartOneAgent},
		{"ResumeChecksTheStateInItsTransaction", testResumeChecksTheStateInItsTransaction},
		{"ResumeWhenTheOldPaneCantBeCleared", testResumeWhenTheOldPaneCantBeCleared},
		{"ResumeThatDoesntStart", testResumeThatDoesntStart},
		{"ResumeAnAgentThatTakesNoPrompt", testResumeAnAgentThatTakesNoPrompt},
		{"ResumeReleasesHeldRequests", testResumeReleasesHeldRequests},
		{"ALatePaneDiedAfterAResume", testALatePaneDiedAfterAResume},
		{"APaneDiedDuringAResume", testAPaneDiedDuringAResume},
		{"APaneDiedJustBeforeAResumesRecord", testAPaneDiedJustBeforeAResumesRecord},
		{"APaneDiedWithItsPaneGone", testAPaneDiedWithItsPaneGone},
		{"ResumeWaitsForAStop", testResumeWaitsForAStop},
		{"StopWaitsForAResume", testStopWaitsForAResume},
		{"ResumeWithAMergedPullRequest", testResumeWithAMergedPullRequest},
		{"StartUpCheckThenResume", testStartUpCheckThenResume},
		{"StartUpCheckWaitsForAResume", testStartUpCheckWaitsForAResume},
		{"APromptTypedAfterAResumeTakesAMark", testAPromptTypedAfterAResumeTakesAMark},
		// alerts_test.go
		{"EachNewWaitNotifiesOnce", testEachNewWaitNotifiesOnce},
		{"EachHeldPermissionNotifies", testEachHeldPermissionNotifies},
		{"FrontDecidesWhetherToNotify", testFrontDecidesWhetherToNotify},
		{"SessionsThatNeverNotify", testSessionsThatNeverNotify},
		{"WaitsWithinSecondsShareANotification", testWaitsWithinSecondsShareANotification},
		{"AMemberThatStoppedWaitingIsNotCounted", testAMemberThatStoppedWaitingIsNotCounted},
		{"RacingWaitsAreAllCounted", testRacingWaitsAreAllCounted},
		{"OneWaitSeenByTwoProcesses", testOneWaitSeenByTwoProcesses},
		{"ANotifierThatFailsOrHangs", testANotifierThatFailsOrHangs},
		{"ARepostThatHangsNamesTheWholeLimit", testARepostThatHangsNamesTheWholeLimit},
		{"AClickThatCantBeMadeStillNotifies", testAClickThatCantBeMadeStillNotifies},
		{"ACancelledPassLeavesTheWait", testACancelledPassLeavesTheWait},
		{"StoreFirstDoesNotNotifyBeforeTheCheck", testStoreFirstDoesNotNotifyBeforeTheCheck},
		{"NobodyNotifiesDuringTheFinishCheck", testNobodyNotifiesDuringTheFinishCheck},
		{"AKilledFinishCheckStillNotifies", testAKilledFinishCheckStillNotifies},
		{"WaitsFromBeforeTheUpdateStayQuiet", testWaitsFromBeforeTheUpdateStayQuiet},
		{"SteeringNotifies", testSteeringNotifies},
		{"AFailedDispatchNotifiesOnce", testAFailedDispatchNotifiesOnce},
		{"ThePollerNotifies", testThePollerNotifies},
	}
	for _, origin := range []string{store.OriginFocus, store.OriginWorkflow} {
		t.Run(origin, func(t *testing.T) {
			sessionOrigin = origin
			defer func() { sessionOrigin = store.OriginFocus }()
			for _, tt := range tests {
				t.Run(tt.name, tt.run)
			}
		})
	}
}
