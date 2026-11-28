package contracts_test

import (
	"encoding/hex"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	eventsv1 "github.com/jhonsferg/corelog/contracts/gen/go/corelog/events/v1"
)

var fixedTime = time.Date(2026, time.November, 28, 10, 30, 0, 0, time.UTC)

func fixedEnvelope() *eventsv1.EventEnvelope {
	return &eventsv1.EventEnvelope{
		Id:                 "0b9f4a4e-8f0e-4b6e-9a53-7f2f3c1d2e10",
		Type:               "issue.created",
		AggregateType:      "issue",
		AggregateId:        "5d3c1a50-31a4-4b8e-a0a5-0d8d5e1c9f22",
		OrganizationId:     "a1b2c3d4-0000-4000-8000-000000000001",
		ActorId:            "a1b2c3d4-0000-4000-8000-000000000002",
		OccurredAt:         timestamppb.New(fixedTime),
		SchemaVersion:      1,
		CorrelationId:      "req-1",
		CausationId:        "evt-0",
		Payload:            []byte(`{"key":"CL-1"}`),
		PayloadContentType: "application/json",
	}
}

func TestEnvelopeRoundTrip(t *testing.T) {
	want := fixedEnvelope()
	raw, err := proto.Marshal(want)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := &eventsv1.EventEnvelope{}
	if err := proto.Unmarshal(raw, got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !proto.Equal(want, got) {
		t.Fatalf("round trip changed the envelope:\nwant %v\ngot  %v", want, got)
	}
}

func TestSessionRevokedRoundTrip(t *testing.T) {
	want := fixedSessionRevoked()
	raw, err := proto.Marshal(want)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := &eventsv1.SessionRevoked{}
	if err := proto.Unmarshal(raw, got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !proto.Equal(want, got) {
		t.Fatalf("round trip changed the event:\nwant %v\ngot  %v", want, got)
	}
	if got.GetReason() != eventsv1.SessionRevokeReason_SESSION_REVOKE_REASON_USER_REVOKED {
		t.Fatalf("reason = %v", got.GetReason())
	}
}

func fixedSessionRevoked() *eventsv1.SessionRevoked {
	return &eventsv1.SessionRevoked{
		UserId:     "a1b2c3d4-0000-4000-8000-000000000002",
		SessionId:  "9c8b7a65-1111-4222-8333-444455556666",
		Reason:     eventsv1.SessionRevokeReason_SESSION_REVOKE_REASON_USER_REVOKED,
		OccurredAt: timestamppb.New(fixedTime),
	}
}

// The golden bytes pin the wire format: a failure here means a field number or type changed,
// which breaks services running an older build.
func TestSessionRevokedGoldenBytes(t *testing.T) {
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(fixedSessionRevoked())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const golden = "0a2461316232633364342d303030302d343030302d383030302d303030303030303030303032122439633862376136352d313131312d343232322d383333332d3434343435353535363636361802220608a8daaad806"
	if got := hex.EncodeToString(raw); got != golden {
		t.Fatalf("wire format changed:\nwant %s\ngot  %s", golden, got)
	}
}
