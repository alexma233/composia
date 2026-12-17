package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"google.golang.org/protobuf/proto"
)

func TestReportServiceConsistencyCheckAuthorizationAndMapping(t *testing.T) {
	t.Parallel()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "other"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"demo": {"main", "other"}}); err != nil {
		t.Fatal(err)
	}
	empty, err := db.GetServiceInstanceSnapshot(ctx, "demo", "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []*agentv1.ServiceConsistencyCheck{serviceInstanceSummaryMessage(empty).GetConsistency(), serviceInstanceDetailMessage(empty, nil).GetConsistency()} {
		if snapshot.GetFiles().GetStatus() != "unknown" || snapshot.GetCompose().GetStatus() != "unknown" || snapshot.GetCheckedAt() != "" {
			t.Fatalf("unchecked mapping: %+v", snapshot)
		}
	}
	now := time.Now().UTC()
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "check", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", RepoRevision: "revision", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	offered, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, "check", offered.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	empty, err = db.GetServiceInstanceSnapshot(ctx, "demo", "main")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) { return token, nil }))
	agentv1connect.RegisterAgentReportServiceHandler(rpcServer, &agentReportServer{db: db})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	server := httptest.NewServer(mux)
	defer server.Close()
	client := func(node string) agentv1connect.AgentReportServiceClient {
		return agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(node)))
	}
	request := &agentv1.ReportServiceConsistencyCheckRequest{AttemptId: "check", ExecutionId: offered.ExecutionID, Files: &agentv1.ServiceConsistencyOutcome{Status: "consistent"}, Compose: &agentv1.ServiceConsistencyOutcome{Status: "drifted", Reasons: []string{"config differs"}}}
	if _, err := client("other").ReportServiceConsistencyCheck(ctx, request); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("foreign report: %v", err)
	}
	stale := proto.CloneOf(request)
	stale.ExecutionId = "stale"
	if _, err := client("main").ReportServiceConsistencyCheck(ctx, stale); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("stale report: %v", err)
	}
	invalid := proto.CloneOf(request)
	invalid.Files.Status = "invalid"
	if _, err := client("main").ReportServiceConsistencyCheck(ctx, invalid); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid status: %v", err)
	}
	if _, err := client("main").ReportServiceConsistencyCheck(ctx, request); err != nil {
		t.Fatal(err)
	}
	record, err := db.GetServiceInstanceSnapshot(ctx, "demo", "main")
	if err != nil {
		t.Fatal(err)
	}
	summary, detail := serviceInstanceSummaryMessage(record).GetConsistency(), serviceInstanceDetailMessage(record, nil).GetConsistency()
	if !proto.Equal(summary, detail) || summary.GetCheckedAt() == "" || summary.GetAttemptId() != "check" || summary.GetRepoRevision() != "revision" || !proto.Equal(summary.GetCompose(), request.GetCompose()) || !proto.Equal(summary.GetFiles(), request.GetFiles()) {
		t.Fatalf("query mapping: %+v", summary)
	}
	if record.RuntimeStatus != empty.RuntimeStatus || record.UpdatedAt != empty.UpdatedAt {
		t.Fatal("report changed runtime state")
	}
	if err := db.CompleteTaskExecution(ctx, "check", offered.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := client("main").ReportServiceConsistencyCheck(ctx, request); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("terminal report: %v", err)
	}
}
