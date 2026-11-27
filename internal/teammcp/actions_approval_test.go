package teammcp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nex-crm/wuphf/internal/team"
)

func approvalAnswer(status, choiceID, choiceText, customText, answeredAt string) brokerInterviewAnswerResponse {
	response := brokerInterviewAnswerResponse{Status: status}
	if choiceID == "" {
		return response
	}
	response.Answered = &struct {
		ChoiceID   string `json:"choice_id,omitempty"`
		ChoiceText string `json:"choice_text,omitempty"`
		CustomText string `json:"custom_text,omitempty"`
		AnsweredAt string `json:"answered_at,omitempty"`
	}{
		ChoiceID:   choiceID,
		ChoiceText: choiceText,
		CustomText: customText,
		AnsweredAt: answeredAt,
	}
	return response
}

func approvalAuditBase() team.ApprovalAuditEntry {
	return team.ApprovalAuditEntry{
		ApprovalRequestID: "request-1",
		TaskID:            "ISSUE-1",
		Platform:          "gmail",
		ActionID:          "GMAIL_SEND_EMAIL",
		ConnectionKey:     "live::gmail::default::key",
		RequestedAt:       "2026-11-27T00:00:00Z",
		Actor:             "cos",
		Channel:           "cos__human",
	}
}

func TestApprovalWaiterTimeout(t *testing.T) {
	var audits []team.ApprovalAuditEntry
	waiter := approvalWaiter{
		timeout:      20 * time.Millisecond,
		pollInterval: time.Millisecond,
		poll: func(context.Context, string) (brokerInterviewAnswerResponse, error) {
			return brokerInterviewAnswerResponse{Status: "pending"}, nil
		},
		audit: func(_ context.Context, entry team.ApprovalAuditEntry) {
			audits = append(audits, entry)
		},
	}

	_, err := waiter.wait(context.Background(), "request-1", "ISSUE-1", "2026-11-27T00:00:00Z", "gmail", "GMAIL_SEND_EMAIL", approvalAuditBase())
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for human approval of GMAIL_SEND_EMAIL on gmail") {
		t.Fatalf("timeout must return the terminal approval error, got %v", err)
	}
	if len(audits) != 1 {
		t.Fatalf("timeout must write one audit entry, got %d", len(audits))
	}
	if audits[0].Outcome != team.ApprovalOutcomeTimedOut || !strings.Contains(audits[0].OutcomeSummary, "20ms") {
		t.Fatalf("timeout audit outcome/summary = %q/%q", audits[0].Outcome, audits[0].OutcomeSummary)
	}
}

func TestApprovalWaiterReject(t *testing.T) {
	var audits []team.ApprovalAuditEntry
	waiter := approvalWaiter{
		timeout:      time.Second,
		pollInterval: time.Millisecond,
		poll: func(context.Context, string) (brokerInterviewAnswerResponse, error) {
			return approvalAnswer("answered", "reject", "Reject", "not now", "2026-11-27T00:00:01Z"), nil
		},
		audit: func(_ context.Context, entry team.ApprovalAuditEntry) {
			audits = append(audits, entry)
		},
	}

	_, err := waiter.wait(context.Background(), "request-1", "ISSUE-1", "2026-11-27T00:00:00Z", "gmail", "GMAIL_SEND_EMAIL", approvalAuditBase())
	if err == nil || !strings.Contains(err.Error(), "human rejected GMAIL_SEND_EMAIL on gmail: not now") {
		t.Fatalf("reject must return the human reason, got %v", err)
	}
	if len(audits) != 1 {
		t.Fatalf("reject must write one audit entry, got %d", len(audits))
	}
	if audits[0].Outcome != team.ApprovalOutcomeRejected || audits[0].OutcomeSummary != "not now" || audits[0].AnsweredAt != "2026-11-27T00:00:01Z" {
		t.Fatalf("reject audit = %+v", audits[0])
	}
}

func TestApprovalWaiterCancel(t *testing.T) {
	var audits []team.ApprovalAuditEntry
	waiter := approvalWaiter{
		timeout:      time.Second,
		pollInterval: time.Millisecond,
		poll: func(context.Context, string) (brokerInterviewAnswerResponse, error) {
			return brokerInterviewAnswerResponse{Status: "cancelled"}, nil
		},
		audit: func(_ context.Context, entry team.ApprovalAuditEntry) {
			audits = append(audits, entry)
		},
	}

	_, err := waiter.wait(context.Background(), "request-1", "ISSUE-1", "2026-11-27T00:00:00Z", "gmail", "GMAIL_SEND_EMAIL", approvalAuditBase())
	if err == nil || !strings.Contains(err.Error(), "human approval canceled for GMAIL_SEND_EMAIL on gmail") {
		t.Fatalf("cancel must return the terminal approval error, got %v", err)
	}
	if len(audits) != 1 || audits[0].Outcome != team.ApprovalOutcomeCancelled {
		t.Fatalf("cancel audit = %+v", audits)
	}
}

func TestApprovalWaiterApprove(t *testing.T) {
	var audits []team.ApprovalAuditEntry
	waiter := approvalWaiter{
		timeout:      time.Second,
		pollInterval: time.Millisecond,
		poll: func(context.Context, string) (brokerInterviewAnswerResponse, error) {
			return approvalAnswer("answered", "approve", "Approve", "", "2026-11-27T00:00:01Z"), nil
		},
		audit: func(_ context.Context, entry team.ApprovalAuditEntry) {
			audits = append(audits, entry)
		},
	}

	got, err := waiter.wait(context.Background(), "request-1", "ISSUE-1", "2026-11-27T00:00:00Z", "gmail", "GMAIL_SEND_EMAIL", approvalAuditBase())
	if err != nil {
		t.Fatalf("approve must succeed: %v", err)
	}
	if got.RequestID != "request-1" || got.IssueID != "ISSUE-1" || got.AnsweredAt != "2026-11-27T00:00:01Z" {
		t.Fatalf("approval context = %+v", got)
	}
	if len(audits) != 0 {
		t.Fatalf("success audit belongs to the execute caller, got %d entries", len(audits))
	}
}
