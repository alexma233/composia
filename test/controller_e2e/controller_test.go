//go:build e2e

package controller_e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

const (
	defaultControllerAddr = "http://127.0.0.1:7001"
	defaultAccessToken    = "dev-admin-token"
	testNodeID            = "main"
	testServiceName       = "host-service"
)

type controllerClients struct {
	system          controllerv1connect.SystemServiceClient
	nodeQuery       controllerv1connect.NodeQueryServiceClient
	nodeMaintenance controllerv1connect.NodeMaintenanceServiceClient
	dockerQuery     controllerv1connect.DockerQueryServiceClient
	dockerCommand   controllerv1connect.DockerCommandServiceClient
	repoQuery       controllerv1connect.RepoQueryServiceClient
	repoCommand     controllerv1connect.RepoCommandServiceClient
	serviceQuery    controllerv1connect.ServiceQueryServiceClient
	serviceCommand  controllerv1connect.ServiceCommandServiceClient
	serviceInst     controllerv1connect.ServiceInstanceServiceClient
	task            controllerv1connect.OperationServiceClient
	backupQuery     controllerv1connect.BackupQueryServiceClient
	backupCommand   controllerv1connect.BackupCommandServiceClient
}

func TestControllerE2EAuth(t *testing.T) {
	ctx := testContext(t)
	baseURL := controllerAPIBaseURL()
	waitForController(t, newControllerClients())
	client := controllerv1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, baseURL, connecthttp.WithReadMaxBytes(0))))

	_, err := client.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{})
	assertConnectCode(t, err, connect.CodeUnauthenticated)

	badClient := controllerv1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(
		http.DefaultClient,
		baseURL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor("not-the-token"),
	))
	_, err = badClient.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{})
	assertConnectCode(t, err, connect.CodeUnauthenticated)
}

func TestControllerE2ESystemAndNodes(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	status, err := clients.system.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{})
	if err != nil {
		t.Fatalf("get system status: %v", err)
	}
	if status.GetVersion() == "" {
		t.Fatalf("expected system status version")
	}
	if status.GetConfiguredNodeCount() != 1 {
		t.Fatalf("configured node count = %d, want 1", status.GetConfiguredNodeCount())
	}
	if status.GetServiceCount() == 0 {
		t.Fatalf("expected at least one declared service")
	}

	config, err := clients.system.GetCurrentConfig(ctx, &controllerv1.GetCurrentConfigRequest{})
	if err != nil {
		t.Fatalf("get current config: %v", err)
	}
	if config.GetListenAddr() == "" {
		t.Fatalf("expected redacted config listen address")
	}
	if !hasNodeConfig(config.GetNodes(), testNodeID) {
		t.Fatalf("expected config to include node %q", testNodeID)
	}
	if !hasAccessToken(config.GetAccessTokens(), "web") {
		t.Fatalf("expected config to include web access token metadata")
	}

	capabilities, err := clients.system.GetCapabilities(ctx, &controllerv1.GetCapabilitiesRequest{})
	if err != nil {
		t.Fatalf("get capabilities: %v", err)
	}
	if capabilities.GetGlobal() == nil || capabilities.GetGlobal().GetBackup().GetEnabled() {
		t.Fatalf("expected backup capability to be present and disabled in e2e fixture")
	}

	nodes, err := clients.nodeQuery.ListNodes(ctx, &controllerv1.ListNodesRequest{})
	if err != nil {
		t.Fatalf("list nodes: %v", err)
	}
	if !hasNodeSummary(nodes.GetNodes(), testNodeID) {
		t.Fatalf("expected node list to include %q", testNodeID)
	}

	node, err := clients.nodeQuery.GetNode(ctx, &controllerv1.GetNodeRequest{NodeId: testNodeID})
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if node.GetNode().GetDisplayName() != "Main" {
		t.Fatalf("node display name = %q, want Main", node.GetNode().GetDisplayName())
	}

	_, err = clients.nodeQuery.GetNode(ctx, &controllerv1.GetNodeRequest{NodeId: "missing-node"})
	assertConnectCode(t, err, connect.CodeNotFound)

	reload, err := clients.system.ReloadControllerConfig(ctx, &controllerv1.ReloadControllerConfigRequest{})
	if err != nil {
		t.Fatalf("reload controller config: %v", err)
	}
	if !reload.GetAccepted() {
		t.Fatalf("expected controller reload to be accepted")
	}
	waitForController(t, clients)
}

func TestControllerE2ERepoAndServices(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	head := repoHead(t, ctx, clients)
	if head.GetHeadRevision() == "" {
		t.Fatalf("expected repo head revision")
	}
	if !head.GetCleanWorktree() {
		t.Fatalf("expected e2e repo worktree to be clean")
	}

	files, err := clients.repoQuery.ListRepoFiles(ctx, &controllerv1.ListRepoFilesRequest{})
	if err != nil {
		t.Fatalf("list repo files: %v", err)
	}
	if !hasRepoEntry(files.GetEntries(), "host-service", true) {
		t.Fatalf("expected repo root to include host-service directory")
	}

	meta, err := clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: "host-service/composia-meta.yaml"})
	if err != nil {
		t.Fatalf("get repo file: %v", err)
	}
	if !strings.Contains(meta.GetContent(), "name: host-service") {
		t.Fatalf("unexpected host-service metadata:\n%s", meta.GetContent())
	}

	validation, err := clients.repoQuery.ValidateRepo(ctx, &controllerv1.ValidateRepoRequest{})
	if err != nil {
		t.Fatalf("validate repo: %v", err)
	}
	if len(validation.GetErrors()) != 0 {
		t.Fatalf("expected valid fixture repo, got %d errors", len(validation.GetErrors()))
	}

	commits, err := clients.repoQuery.ListRepoCommits(ctx, &controllerv1.ListRepoCommitsRequest{PageSize: 5})
	if err != nil {
		t.Fatalf("list repo commits: %v", err)
	}
	if len(commits.GetCommits()) == 0 {
		t.Fatalf("expected seeded repo commit history")
	}

	_, err = clients.repoCommand.SyncRepo(ctx, &controllerv1.SyncRepoRequest{})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: "missing/file.txt"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: "../outside"})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	workspaces, err := clients.serviceQuery.ListServiceWorkspaces(ctx, &controllerv1.ListServiceWorkspacesRequest{})
	if err != nil {
		t.Fatalf("list service workspaces: %v", err)
	}
	if !hasWorkspace(workspaces.GetWorkspaces(), "host-service", testServiceName) {
		t.Fatalf("expected host-service workspace")
	}

	workspace, err := clients.serviceQuery.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: "host-service"})
	if err != nil {
		t.Fatalf("get service workspace: %v", err)
	}
	if workspace.GetWorkspace().GetServiceName() != testServiceName {
		t.Fatalf("workspace service name = %q, want %q", workspace.GetWorkspace().GetServiceName(), testServiceName)
	}

	_, err = clients.serviceQuery.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: "missing-workspace"})
	assertConnectCode(t, err, connect.CodeNotFound)

	services, err := clients.serviceQuery.ListServices(ctx, &controllerv1.ListServicesRequest{PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	if !hasServiceSummary(services.GetServices(), testServiceName) {
		t.Fatalf("expected service list to include %q", testServiceName)
	}

	servicePage, err := clients.serviceQuery.ListServices(ctx, &controllerv1.ListServicesRequest{PageSize: 1, Page: 1})
	if err != nil {
		t.Fatalf("list paged services: %v", err)
	}
	if servicePage.GetTotalCount() == 0 || len(servicePage.GetServices()) > 1 {
		t.Fatalf("unexpected paged service response: total=%d len=%d", servicePage.GetTotalCount(), len(servicePage.GetServices()))
	}

	missingStatusServices, err := clients.serviceQuery.ListServices(ctx, &controllerv1.ListServicesRequest{RuntimeStatus: "controller-e2e-missing-status", PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list services by missing status: %v", err)
	}
	if missingStatusServices.GetTotalCount() != 0 || len(missingStatusServices.GetServices()) != 0 {
		t.Fatalf("expected missing status service filter to return no services")
	}

	service, err := clients.serviceQuery.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if service.GetName() != testServiceName || !containsString(service.GetNodes(), testNodeID) {
		t.Fatalf("unexpected service detail: %+v", service)
	}

	imageChecks, err := clients.serviceQuery.GetServiceImageUpdateChecks(ctx, &controllerv1.GetServiceImageUpdateChecksRequest{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("get service image update checks: %v", err)
	}
	if len(imageChecks.GetChecks()) != 0 {
		t.Fatalf("expected no image update checks in fixture, got %d", len(imageChecks.GetChecks()))
	}

	instances, err := clients.serviceInst.ListServiceInstances(ctx, &controllerv1.ListServiceInstancesRequest{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("list service instances: %v", err)
	}
	if !hasServiceInstance(instances.GetInstances(), testServiceName, testNodeID) {
		t.Fatalf("expected %s instance on %s", testServiceName, testNodeID)
	}

	instance, err := clients.serviceInst.GetServiceInstance(ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: testServiceName, NodeId: testNodeID})
	if err != nil {
		t.Fatalf("get service instance: %v", err)
	}
	if instance.GetInstance().GetServiceName() != testServiceName || instance.GetInstance().GetNodeId() != testNodeID {
		t.Fatalf("unexpected service instance: %+v", instance.GetInstance())
	}

	_, err = clients.serviceInst.GetServiceInstance(ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: testServiceName, NodeId: "missing-node"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.serviceQuery.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "missing-service"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.serviceCommand.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: testServiceName, SourceNodeId: testNodeID, TargetNodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)
}

func TestControllerE2ERepoWrites(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	baseRevision := repoHead(t, ctx, clients).GetHeadRevision()
	workspace := fmt.Sprintf("controller-e2e-%d", time.Now().UnixNano())

	created, err := clients.repoCommand.CreateRepoDirectory(ctx, &controllerv1.CreateRepoDirectoryRequest{
		Path:          workspace,
		BaseRevision:  baseRevision,
		CommitMessage: "Create controller e2e workspace",
	})
	if err != nil {
		t.Fatalf("create repo directory: %v", err)
	}
	if created.GetCommitId() == "" {
		t.Fatalf("expected create directory commit id")
	}

	_, err = clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
		Path:          workspace + "/README.md",
		Content:       "# Controller E2E\n",
		BaseRevision:  baseRevision,
		CommitMessage: "Stale controller e2e write",
	})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	baseRevision = created.GetCommitId()
	updated, err := clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
		Path:          workspace + "/README.md",
		Content:       "# Controller E2E\n",
		BaseRevision:  baseRevision,
		CommitMessage: "Write controller e2e file",
	})
	if err != nil {
		t.Fatalf("update repo file: %v", err)
	}

	file, err := clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: workspace + "/README.md"})
	if err != nil {
		t.Fatalf("get written repo file: %v", err)
	}
	if file.GetContent() != "# Controller E2E\n" {
		t.Fatalf("written file content = %q", file.GetContent())
	}

	moved, err := clients.repoCommand.MoveRepoPath(ctx, &controllerv1.MoveRepoPathRequest{
		SourcePath:      workspace + "/README.md",
		DestinationPath: workspace + "/NOTES.md",
		BaseRevision:    updated.GetCommitId(),
		CommitMessage:   "Move controller e2e file",
	})
	if err != nil {
		t.Fatalf("move repo path: %v", err)
	}

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: workspace + "/NOTES.md"})
	if err != nil {
		t.Fatalf("get moved repo file: %v", err)
	}

	deleted, err := clients.repoCommand.DeleteRepoPath(ctx, &controllerv1.DeleteRepoPathRequest{
		Path:          workspace,
		BaseRevision:  moved.GetCommitId(),
		CommitMessage: "Delete controller e2e workspace",
	})
	if err != nil {
		t.Fatalf("delete repo path: %v", err)
	}
	if deleted.GetCommitId() == "" {
		t.Fatalf("expected delete commit id")
	}

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: workspace + "/NOTES.md"})
	assertConnectCode(t, err, connect.CodeNotFound)
}

func TestControllerE2ERepoContractsAndValidation(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	recursive, err := clients.repoQuery.ListRepoFiles(ctx, &controllerv1.ListRepoFilesRequest{Recursive: true})
	if err != nil {
		t.Fatalf("list recursive repo files: %v", err)
	}
	if !hasRepoEntryPath(recursive.GetEntries(), "host-service/composia-meta.yaml", false) {
		t.Fatalf("expected recursive repo listing to include host-service/composia-meta.yaml")
	}

	_, err = clients.repoQuery.ListRepoFiles(ctx, &controllerv1.ListRepoFilesRequest{Path: "host-service/composia-meta.yaml"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	baseRevision := repoHead(t, ctx, clients).GetHeadRevision()
	_, err = clients.repoCommand.CreateRepoDirectory(ctx, &controllerv1.CreateRepoDirectoryRequest{Path: "host-service", BaseRevision: baseRevision, CommitMessage: "Create existing controller e2e directory"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: "host-service", Content: "not a file", BaseRevision: baseRevision, CommitMessage: "Write directory as file"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.repoCommand.MoveRepoPath(ctx, &controllerv1.MoveRepoPathRequest{SourcePath: "missing-source", DestinationPath: "missing-destination", BaseRevision: baseRevision, CommitMessage: "Move missing controller e2e path"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.repoCommand.DeleteRepoPath(ctx, &controllerv1.DeleteRepoPathRequest{Path: "missing-delete", BaseRevision: baseRevision, CommitMessage: "Delete missing controller e2e path"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	workspace := fmt.Sprintf("controller-e2e-invalid-%d", time.Now().UnixNano())
	cleanupWorkspace := true
	defer func() {
		if cleanupWorkspace {
			cleanupRepoPath(t, ctx, clients, workspace)
		}
	}()

	created, err := clients.repoCommand.CreateRepoDirectory(ctx, &controllerv1.CreateRepoDirectoryRequest{
		Path:          workspace,
		BaseRevision:  baseRevision,
		CommitMessage: "Create invalid controller e2e workspace",
	})
	if err != nil {
		t.Fatalf("create invalid repo workspace: %v", err)
	}

	invalidMetaPath := workspace + "/composia-meta.yaml"
	updated, err := clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
		Path:          invalidMetaPath,
		Content:       "name: controller-e2e-invalid\nnodes:\n  - missing-node\n",
		BaseRevision:  created.GetCommitId(),
		CommitMessage: "Write invalid controller e2e metadata",
	})
	if err != nil {
		t.Fatalf("write invalid repo metadata: %v", err)
	}

	validation, err := clients.repoQuery.ValidateRepo(ctx, &controllerv1.ValidateRepoRequest{})
	if err != nil {
		t.Fatalf("validate invalid repo: %v", err)
	}
	if !hasValidationErrorPath(validation.GetErrors(), invalidMetaPath) {
		t.Fatalf("expected validation error for %s, got %+v", invalidMetaPath, validation.GetErrors())
	}

	deleted, err := clients.repoCommand.DeleteRepoPath(ctx, &controllerv1.DeleteRepoPathRequest{
		Path:          workspace,
		BaseRevision:  updated.GetCommitId(),
		CommitMessage: "Delete invalid controller e2e workspace",
	})
	if err != nil {
		t.Fatalf("delete invalid repo workspace: %v", err)
	}
	if deleted.GetCommitId() == "" {
		t.Fatalf("expected invalid workspace delete commit id")
	}
	cleanupWorkspace = false
}

func TestControllerE2ESecrets(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	const secretFilePath = "host-service/.secret.env.enc"
	const initialContent = "TOKEN=controller-e2e-before\n"
	const updatedContent = "TOKEN=controller-e2e-after\n"

	secret, err := clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: secretFilePath})
	if err != nil {
		t.Fatalf("get configured secret: %v", err)
	}
	if secret.GetPath() != secretFilePath || secret.GetContent() != initialContent {
		t.Fatalf("unexpected secret response: %+v", secret)
	}

	_, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: "../outside.env.enc"})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: secretFilePath, Content: updatedContent})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	head := repoHead(t, ctx, clients)
	_, err = clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: "/outside.env.enc", Content: updatedContent, BaseRevision: head.GetHeadRevision()})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	workspace := fmt.Sprintf("controller-e2e-secret-base-%d", time.Now().UnixNano())
	created, err := clients.repoCommand.CreateRepoDirectory(ctx, &controllerv1.CreateRepoDirectoryRequest{
		Path:          workspace,
		BaseRevision:  head.GetHeadRevision(),
		CommitMessage: "Create secret base revision marker",
	})
	if err != nil {
		t.Fatalf("create secret base revision marker: %v", err)
	}
	defer cleanupRepoPath(t, ctx, clients, workspace)

	_, err = clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
		Path:          secretFilePath,
		Content:       updatedContent,
		BaseRevision:  head.GetHeadRevision(),
		CommitMessage: "Stale controller e2e secret update",
	})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	updated, err := clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
		Path:          secretFilePath,
		Content:       updatedContent,
		BaseRevision:  created.GetCommitId(),
		CommitMessage: "Update controller e2e secret",
	})
	if err != nil {
		t.Fatalf("update configured secret: %v", err)
	}
	if updated.GetCommitId() == "" {
		t.Fatalf("expected secret update commit id")
	}
	defer func() {
		head := repoHead(t, ctx, clients)
		_, err := clients.repoCommand.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{
			Path:          secretFilePath,
			Content:       initialContent,
			BaseRevision:  head.GetHeadRevision(),
			CommitMessage: "Restore controller e2e secret",
		})
		if err != nil {
			t.Logf("restore controller e2e secret: %v", err)
		}
	}()

	secret, err = clients.repoQuery.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: secretFilePath})
	if err != nil {
		t.Fatalf("get updated secret: %v", err)
	}
	if secret.GetContent() != updatedContent {
		t.Fatalf("updated secret content = %q, want %q", secret.GetContent(), updatedContent)
	}
}

func TestControllerE2EFeatureContracts(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	backups, err := clients.backupQuery.ListBackups(ctx, &controllerv1.ListBackupsRequest{PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if backups.GetTotalCount() < uint32(len(backups.GetBackups())) {
		t.Fatalf("backup total_count = %d, returned %d", backups.GetTotalCount(), len(backups.GetBackups()))
	}

	_, err = clients.backupQuery.GetBackup(ctx, &controllerv1.GetBackupRequest{BackupId: "missing-backup"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.backupCommand.RestoreBackup(ctx, &controllerv1.RestoreBackupRequest{BackupId: "missing-backup", NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.task.GetOperation(ctx, &controllerv1.GetOperationRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.task.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: "missing-task"})
	assertConnectCode(t, err, connect.CodeNotFound)

	taskLogStream, err := clients.task.TailOperationLogs(ctx, &controllerv1.TailOperationLogsRequest{Id: "missing-task"})
	assertStreamConnectCode(t, taskLogStream, err, connect.CodeNotFound)

	_, err = clients.task.RetryOperation(withSource(ctx, "web"), &controllerv1.RetryOperationRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.task.RetryOperation(withSource(ctx, "web"), &controllerv1.RetryOperationRequest{OperationId: "missing-task"})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.task.ResolveOperationConfirmation(withSource(ctx, "web"), &controllerv1.ResolveOperationConfirmationRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.task.ResolveOperationConfirmation(withSource(ctx, "web"), &controllerv1.ResolveOperationConfirmationRequest{OperationId: "missing-task", Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), &controllerv1.RunServiceActionRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), &controllerv1.RunServiceActionRequest{ServiceName: "missing-service", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	assertConnectCode(t, err, connect.CodeNotFound)

	_, err = clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), &controllerv1.RunServiceActionRequest{ServiceName: testServiceName})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), &controllerv1.RunServiceActionRequest{ServiceName: testServiceName, Action: controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.serviceCommand.MigrateService(withSource(ctx, "web"), &controllerv1.MigrateServiceRequest{ServiceName: "missing-service", SourceNodeId: testNodeID, TargetNodeId: "other-node"})
	assertConnectCode(t, err, connect.CodeNotFound)

	stats, err := clients.nodeQuery.GetNodeDockerStats(ctx, &controllerv1.GetNodeDockerStatsRequest{NodeId: testNodeID})
	if err != nil {
		t.Fatalf("get node docker stats: %v", err)
	}
	if stats.GetStats() == nil {
		t.Fatalf("expected docker stats message")
	}

	_, err = clients.nodeMaintenance.ReloadNodeCaddy(withSource(ctx, "web"), &controllerv1.ReloadNodeCaddyRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.nodeMaintenance.SyncNodeCaddyFiles(withSource(ctx, "web"), &controllerv1.SyncNodeCaddyFilesRequest{NodeId: testNodeID, ServiceName: testServiceName})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.nodeMaintenance.InitNodeRustic(withSource(ctx, "web"), &controllerv1.InitNodeRusticRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.nodeMaintenance.ForgetNodeRustic(withSource(ctx, "web"), &controllerv1.ForgetNodeRusticRequest{NodeId: testNodeID, ServiceName: testServiceName, DataName: "data"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.nodeMaintenance.PruneNodeRustic(withSource(ctx, "web"), &controllerv1.PruneNodeRusticRequest{NodeId: testNodeID, ServiceName: testServiceName, DataName: "data"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.nodeMaintenance.PruneNodeDocker(withSource(ctx, "web"), &controllerv1.PruneNodeDockerRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.nodeQuery.GetNodeDockerStats(ctx, &controllerv1.GetNodeDockerStatsRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{NodeId: "missing-node"})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.dockerQuery.InspectNodeContainer(ctx, &controllerv1.InspectNodeContainerRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RunContainerAction(withSource(ctx, "web"), &controllerv1.RunContainerActionRequest{NodeId: testNodeID, ContainerId: "container"})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RemoveContainer(withSource(ctx, "web"), &controllerv1.RemoveContainerRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	logStream, err := clients.dockerCommand.GetContainerLogs(ctx, &controllerv1.GetContainerLogsRequest{NodeId: testNodeID})
	assertStreamConnectCode(t, logStream, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.OpenContainerExec(ctx, &controllerv1.OpenContainerExecRequest{NodeId: testNodeID, ContainerId: "container"})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RunContainerExec(ctx, &controllerv1.RunContainerExecRequest{NodeId: testNodeID, ContainerId: "container"})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RemoveNetwork(withSource(ctx, "web"), &controllerv1.RemoveNetworkRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RemoveVolume(withSource(ctx, "web"), &controllerv1.RemoveVolumeRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)

	_, err = clients.dockerCommand.RemoveImage(withSource(ctx, "web"), &controllerv1.RemoveImageRequest{NodeId: testNodeID})
	assertConnectCode(t, err, connect.CodeInvalidArgument)
}

func TestControllerE2EDockerQueriesAndExec(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)
	waitForNodeOnline(t, ctx, clients, testNodeID)

	containers := listContainers(t, ctx, clients)
	container := chooseExecContainer(t, containers)

	pagedContainers, err := clients.dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{NodeId: testNodeID, PageSize: 1, Page: 1})
	if err != nil {
		t.Fatalf("list paged node containers: %v", err)
	}
	if pagedContainers.GetTotalCount() == 0 || len(pagedContainers.GetContainers()) != 1 {
		t.Fatalf("expected one paged container with non-zero total, got total=%d len=%d", pagedContainers.GetTotalCount(), len(pagedContainers.GetContainers()))
	}

	searchedContainers, err := clients.dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{NodeId: testNodeID, PageSize: 10, Page: 1, Search: container.GetName()})
	if err != nil {
		t.Fatalf("search node containers: %v", err)
	}
	if !hasContainerInfo(searchedContainers.GetContainers(), container.GetId()) {
		t.Fatalf("expected container search for %q to include %q", container.GetName(), container.GetId())
	}

	containerInspect, err := clients.dockerQuery.InspectNodeContainer(ctx, &controllerv1.InspectNodeContainerRequest{NodeId: testNodeID, ContainerId: container.GetId()})
	if err != nil {
		t.Fatalf("inspect node container: %v", err)
	}
	if !strings.Contains(containerInspect.GetRawJson(), shortID(container.GetId())) && !strings.Contains(containerInspect.GetRawJson(), container.GetName()) {
		t.Fatalf("unexpected container inspect payload")
	}

	networks, err := clients.dockerQuery.ListNodeNetworks(ctx, &controllerv1.ListNodeNetworksRequest{NodeId: testNodeID, PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list node networks: %v", err)
	}
	if networks.GetTotalCount() == 0 || len(networks.GetNetworks()) == 0 {
		t.Fatalf("expected at least one docker network")
	}
	networkInspect, err := clients.dockerQuery.InspectNodeNetwork(ctx, &controllerv1.InspectNodeNetworkRequest{NodeId: testNodeID, NetworkId: networks.GetNetworks()[0].GetId()})
	if err != nil {
		t.Fatalf("inspect node network: %v", err)
	}
	if strings.TrimSpace(networkInspect.GetRawJson()) == "" {
		t.Fatalf("expected network inspect JSON")
	}

	volumes, err := clients.dockerQuery.ListNodeVolumes(ctx, &controllerv1.ListNodeVolumesRequest{NodeId: testNodeID, PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list node volumes: %v", err)
	}
	if len(volumes.GetVolumes()) > 0 {
		volumeInspect, err := clients.dockerQuery.InspectNodeVolume(ctx, &controllerv1.InspectNodeVolumeRequest{NodeId: testNodeID, VolumeName: volumes.GetVolumes()[0].GetName()})
		if err != nil {
			t.Fatalf("inspect node volume: %v", err)
		}
		if strings.TrimSpace(volumeInspect.GetRawJson()) == "" {
			t.Fatalf("expected volume inspect JSON")
		}
	}

	images, err := clients.dockerQuery.ListNodeImages(ctx, &controllerv1.ListNodeImagesRequest{NodeId: testNodeID, PageSize: 10, Page: 1})
	if err != nil {
		t.Fatalf("list node images: %v", err)
	}
	if images.GetTotalCount() == 0 || len(images.GetImages()) == 0 {
		t.Fatalf("expected at least one docker image")
	}
	imageInspect, err := clients.dockerQuery.InspectNodeImage(ctx, &controllerv1.InspectNodeImageRequest{NodeId: testNodeID, ImageId: images.GetImages()[0].GetId()})
	if err != nil {
		t.Fatalf("inspect node image: %v", err)
	}
	if strings.TrimSpace(imageInspect.GetRawJson()) == "" {
		t.Fatalf("expected image inspect JSON")
	}

	execResult, err := clients.dockerCommand.RunContainerExec(ctx, &controllerv1.RunContainerExecRequest{
		NodeId:         testNodeID,
		ContainerId:    container.GetId(),
		Command:        []string{"/bin/sh", "-c", "printf composia-controller-e2e"},
		TimeoutSeconds: 10,
		MaxOutputBytes: 1024,
	})
	if err != nil {
		t.Fatalf("run container exec: %v", err)
	}
	if execResult.GetExitCode() != 0 || execResult.GetStdout() != "composia-controller-e2e" {
		t.Fatalf("unexpected exec result: exit=%d stdout=%q stderr=%q", execResult.GetExitCode(), execResult.GetStdout(), execResult.GetStderr())
	}

	stdinResult, err := clients.dockerCommand.RunContainerExec(ctx, &controllerv1.RunContainerExecRequest{
		NodeId:         testNodeID,
		ContainerId:    container.GetId(),
		Command:        []string{"/bin/sh", "-c", "cat"},
		Stdin:          []byte("stdin-through-exec"),
		TimeoutSeconds: 10,
		MaxOutputBytes: 1024,
	})
	if err != nil {
		t.Fatalf("run container exec with stdin: %v", err)
	}
	if stdinResult.GetExitCode() != 0 || stdinResult.GetStdout() != "stdin-through-exec" {
		t.Fatalf("unexpected stdin exec result: exit=%d stdout=%q stderr=%q", stdinResult.GetExitCode(), stdinResult.GetStdout(), stdinResult.GetStderr())
	}

	truncatedResult, err := clients.dockerCommand.RunContainerExec(ctx, &controllerv1.RunContainerExecRequest{
		NodeId:         testNodeID,
		ContainerId:    container.GetId(),
		Command:        []string{"/bin/sh", "-c", "printf 1234567890"},
		TimeoutSeconds: 10,
		MaxOutputBytes: 4,
	})
	if err != nil {
		t.Fatalf("run truncated container exec: %v", err)
	}
	if truncatedResult.GetExitCode() != 0 || truncatedResult.GetStdout() != "1234" || !truncatedResult.GetStdoutTruncated() {
		t.Fatalf("unexpected truncated exec result: exit=%d stdout=%q truncated=%t", truncatedResult.GetExitCode(), truncatedResult.GetStdout(), truncatedResult.GetStdoutTruncated())
	}

	containerLogChunk := firstContainerLogChunk(t, ctx, clients, container.GetId())
	if strings.TrimSpace(containerLogChunk) == "" {
		t.Fatalf("expected non-empty container log chunk")
	}
}

func TestControllerE2ETasks(t *testing.T) {
	ctx := testContext(t)
	clients := newControllerClients()
	waitForController(t, clients)

	restartReq := &controllerv1.RunServiceActionRequest{
		ServiceName: testServiceName,
		Action:      controllerv1.ServiceAction_SERVICE_ACTION_RESTART,
	}
	_, err := clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), restartReq)
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	deployReq := &controllerv1.RunServiceActionRequest{
		ServiceName: testServiceName,
		Action:      controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY,
	}
	deploy, err := clients.serviceCommand.RunServiceAction(withSource(ctx, "web"), deployReq)
	if err != nil {
		t.Fatalf("run deploy action: %v", err)
	}
	if len(deploy.GetAttempts()) != 1 || deploy.GetAttempts()[0].GetAttemptId() == "" {
		t.Fatalf("expected one deploy task, got %+v", deploy.GetAttempts())
	}

	taskID := deploy.GetAttempts()[0].GetAttemptId()
	taskDetail := waitForTaskStatus(t, ctx, clients, taskID, controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED)
	if taskDetail.GetType() != controllerv1.TaskType_TASK_TYPE_DEPLOY {
		t.Fatalf("task type = %s, want DEPLOY", taskDetail.GetType())
	}
	if taskDetail.GetSource() != controllerv1.TaskSource_TASK_SOURCE_WEB {
		t.Fatalf("task source = %s, want WEB", taskDetail.GetSource())
	}
	if taskDetail.GetServiceName() != testServiceName || taskDetail.GetNodeId() != testNodeID {
		t.Fatalf("unexpected task target: service=%q node=%q", taskDetail.GetServiceName(), taskDetail.GetNodeId())
	}
	if len(taskDetail.Attempts[0].GetSteps()) == 0 {
		t.Fatalf("expected deploy task steps")
	}

	logChunk := firstTaskLogChunk(t, ctx, clients, taskID)
	if strings.TrimSpace(logChunk) == "" {
		t.Fatalf("expected non-empty task log chunk")
	}

	_, err = clients.task.ResolveOperationConfirmation(withSource(ctx, "web"), &controllerv1.ResolveOperationConfirmationRequest{OperationId: taskID, Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	_, err = clients.task.CreateMigrationRollback(withSource(ctx, "web"), &controllerv1.CreateMigrationRollbackRequest{OperationId: taskID, DeploySource: true})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)

	filtered, err := clients.task.ListOperations(ctx, &controllerv1.ListOperationsRequest{
		Status:      []controllerv1.TaskStatus{controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED},
		ServiceName: []string{testServiceName},
		Type:        []controllerv1.TaskType{controllerv1.TaskType_TASK_TYPE_DEPLOY},
		PageSize:    10,
		Page:        1,
	})
	if err != nil {
		t.Fatalf("list filtered tasks: %v", err)
	}
	operationID := deploy.GetAttempts()[0].GetOperationId()
	if operationID == "" || operationID == taskID || !hasOperationSummary(filtered.GetOperations(), operationID) {
		t.Fatalf("expected filtered tasks to include deploy operation %q", operationID)
	}
	operation, err := clients.task.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: operationID})
	if err != nil || len(operation.GetAttempts()) != 1 || operation.GetAttempts()[0].GetAttemptId() != taskID || operation.GetSucceededCount() != 1 || operation.GetRetry().GetEnabled() {
		t.Fatalf("unexpected deploy operation: %v, %v", operation, err)
	}

	excluded, err := clients.task.ListOperations(ctx, &controllerv1.ListOperationsRequest{
		ExcludeStatus:      []controllerv1.TaskStatus{controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED},
		ExcludeServiceName: []string{"not-" + testServiceName},
		ExcludeType:        []controllerv1.TaskType{controllerv1.TaskType_TASK_TYPE_RESTART},
		PageSize:           20,
		Page:               1,
	})
	if err != nil {
		t.Fatalf("list excluded tasks: %v", err)
	}
	if hasOperationSummary(excluded.GetOperations(), operationID) {
		t.Fatalf("expected exclude_status to remove succeeded operation %q", operationID)
	}

	_, err = clients.task.RetryOperation(withSource(ctx, "cli"), &controllerv1.RetryOperationRequest{OperationId: operationID})
	assertConnectCode(t, err, connect.CodeFailedPrecondition)
}

func newControllerClients() controllerClients {
	baseURL := controllerAPIBaseURL()
	client := connect.NewClient(connecthttp.NewTransport(http.DefaultClient, baseURL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(accessToken()))
	return controllerClients{
		system:          controllerv1connect.NewSystemServiceClient(client),
		nodeQuery:       controllerv1connect.NewNodeQueryServiceClient(client),
		nodeMaintenance: controllerv1connect.NewNodeMaintenanceServiceClient(client),
		dockerQuery:     controllerv1connect.NewDockerQueryServiceClient(client),
		dockerCommand:   controllerv1connect.NewDockerCommandServiceClient(client),
		repoQuery:       controllerv1connect.NewRepoQueryServiceClient(client),
		repoCommand:     controllerv1connect.NewRepoCommandServiceClient(client),
		serviceQuery:    controllerv1connect.NewServiceQueryServiceClient(client),
		serviceCommand:  controllerv1connect.NewServiceCommandServiceClient(client),
		serviceInst:     controllerv1connect.NewServiceInstanceServiceClient(client),
		task:            controllerv1connect.NewOperationServiceClient(client),
		backupQuery:     controllerv1connect.NewBackupQueryServiceClient(client),
		backupCommand:   controllerv1connect.NewBackupCommandServiceClient(client),
	}
}

func controllerAPIBaseURL() string {
	addr := strings.TrimSpace(os.Getenv("COMPOSIA_E2E_CONTROLLER_ADDR"))
	if addr == "" {
		addr = defaultControllerAddr
	}
	return rpcutil.JoinBaseURL(addr, rpcutil.ControllerAPIBasePath)
}

func accessToken() string {
	token := strings.TrimSpace(os.Getenv("COMPOSIA_E2E_ACCESS_TOKEN"))
	if token == "" {
		return defaultAccessToken
	}
	return token
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func waitForController(t *testing.T, clients controllerClients) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, lastErr = clients.system.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{})
		cancel()
		if lastErr == nil {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("controller did not become ready: %v", lastErr)
}

func repoHead(t *testing.T, ctx context.Context, clients controllerClients) *controllerv1.GetRepoHeadResponse {
	t.Helper()
	head, err := clients.repoQuery.GetRepoHead(ctx, &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	return head
}

func cleanupRepoPath(t *testing.T, ctx context.Context, clients controllerClients, path string) {
	t.Helper()
	head, err := clients.repoQuery.GetRepoHead(ctx, &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Logf("cleanup get repo head for %q: %v", path, err)
		return
	}
	_, err = clients.repoCommand.DeleteRepoPath(ctx, &controllerv1.DeleteRepoPathRequest{
		Path:          path,
		BaseRevision:  head.GetHeadRevision(),
		CommitMessage: "Cleanup controller e2e workspace",
	})
	if err == nil {
		return
	}
	if code := connect.CodeOf(err); code == connect.CodeFailedPrecondition || code == connect.CodeNotFound {
		return
	}
	t.Logf("cleanup delete repo path %q: %v", path, err)
}

func waitForTaskStatus(t *testing.T, ctx context.Context, clients controllerClients, taskID string, want controllerv1.TaskStatus) *controllerv1.Operation {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last *controllerv1.Operation
	for time.Now().Before(deadline) {
		resp, err := clients.task.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: taskID})
		if err != nil {
			t.Fatalf("get task %s: %v", taskID, err)
		}
		last = resp
		if last.GetStatus() == want {
			return last
		}
		if isTerminalTaskStatus(last.GetStatus()) {
			t.Fatalf("task %s reached %s, want %s: %s", taskID, last.GetStatus(), want, last.GetErrorSummary())
		}
		time.Sleep(1 * time.Second)
	}
	if last == nil {
		t.Fatalf("task %s did not become visible", taskID)
	}
	t.Fatalf("task %s status = %s after timeout, want %s", taskID, last.GetStatus(), want)
	return nil
}

func firstTaskLogChunk(t *testing.T, ctx context.Context, clients controllerClients, taskID string) string {
	t.Helper()
	streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stream, err := clients.task.TailOperationLogs(streamCtx, &controllerv1.TailOperationLogsRequest{Id: taskID})
	if err != nil {
		t.Fatalf("tail task logs: %v", err)
	}
	defer func() { _ = stream.Close() }()
	msg, err := stream.Receive()
	if err != nil {
		t.Fatalf("expected task log chunk, got err=%v", err)
	}
	return msg.GetContent()
}

func firstContainerLogChunk(t *testing.T, ctx context.Context, clients controllerClients, containerID string) string {
	t.Helper()
	streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stream, err := clients.dockerCommand.GetContainerLogs(streamCtx, &controllerv1.GetContainerLogsRequest{NodeId: testNodeID, ContainerId: containerID, Tail: "20"})
	if err != nil {
		t.Fatalf("get container logs: %v", err)
	}
	defer func() { _ = stream.Close() }()
	msg, err := stream.Receive()
	if err != nil {
		t.Fatalf("expected container log chunk, got err=%v", err)
	}
	return msg.GetContent()
}

func waitForNodeOnline(t *testing.T, ctx context.Context, clients controllerClients, nodeID string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := clients.nodeQuery.GetNode(ctx, &controllerv1.GetNodeRequest{NodeId: nodeID})
		if err != nil {
			t.Fatalf("get node while waiting online: %v", err)
		}
		if resp.GetNode().GetIsOnline() {
			return
		}
		time.Sleep(1 * time.Second)
	}
	t.Fatalf("node %q did not become online", nodeID)
}

func listContainers(t *testing.T, ctx context.Context, clients controllerClients) []*controllerv1.ContainerInfo {
	t.Helper()
	resp, err := clients.dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{NodeId: testNodeID, PageSize: 50, Page: 1})
	if err != nil {
		t.Fatalf("list node containers: %v", err)
	}
	if resp.GetTotalCount() == 0 || len(resp.GetContainers()) == 0 {
		t.Fatalf("expected at least one docker container")
	}
	return resp.GetContainers()
}

func chooseExecContainer(t *testing.T, containers []*controllerv1.ContainerInfo) *controllerv1.ContainerInfo {
	t.Helper()
	for _, container := range containers {
		name := container.GetName()
		if container.GetState() == "running" && strings.Contains(name, "composia-e2e-exec") {
			return container
		}
	}
	t.Fatalf("expected running composia-e2e-exec fixture container")
	return nil
}

func shortID(id string) string {
	if len(id) < 12 {
		return id
	}
	return id[:12]
}

func withSource(ctx context.Context, source string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("X-Composia-Source", source)
	return ctx
}

func assertStreamConnectCode[T any](t *testing.T, stream interface {
	Receive() (*T, error)
	Close() error
}, err error, code connect.Code) {
	t.Helper()
	if err != nil {
		assertConnectCode(t, err, code)
		return
	}
	defer func() { _ = stream.Close() }()
	_, err = stream.Receive()
	if err == nil {
		t.Fatalf("expected stream connect code %s, got message", code)
	}
	assertConnectCode(t, err, code)
}

func assertConnectCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected connect code %s, got nil", code)
	}
	if got := connect.CodeOf(err); got != code {
		t.Fatalf("connect code = %s, want %s: %v", got, code, err)
	}
}

func isTerminalTaskStatus(status controllerv1.TaskStatus) bool {
	switch status {
	case controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, controllerv1.TaskStatus_TASK_STATUS_FAILED, controllerv1.TaskStatus_TASK_STATUS_CANCELLED:
		return true
	default:
		return false
	}
}

func hasNodeConfig(nodes []*controllerv1.NodeConfigSummary, nodeID string) bool {
	for _, node := range nodes {
		if node.GetId() == nodeID {
			return true
		}
	}
	return false
}

func hasAccessToken(tokens []*controllerv1.AccessTokenSummary, name string) bool {
	for _, token := range tokens {
		if token.GetName() == name && token.GetEnabled() {
			return true
		}
	}
	return false
}

func hasNodeSummary(nodes []*controllerv1.NodeSummary, nodeID string) bool {
	for _, node := range nodes {
		if node.GetNodeId() == nodeID {
			return true
		}
	}
	return false
}

func hasRepoEntry(entries []*controllerv1.RepoFileEntry, name string, isDir bool) bool {
	for _, entry := range entries {
		if entry.GetName() == name && entry.GetIsDir() == isDir {
			return true
		}
	}
	return false
}

func hasRepoEntryPath(entries []*controllerv1.RepoFileEntry, path string, isDir bool) bool {
	for _, entry := range entries {
		if entry.GetPath() == path && entry.GetIsDir() == isDir {
			return true
		}
	}
	return false
}

func hasValidationErrorPath(errors []*controllerv1.RepoValidationError, path string) bool {
	for _, validationError := range errors {
		if validationError.GetPath() == path {
			return true
		}
	}
	return false
}

func hasWorkspace(workspaces []*controllerv1.ServiceWorkspaceSummary, folder, serviceName string) bool {
	for _, workspace := range workspaces {
		if workspace.GetFolder() == folder && workspace.GetServiceName() == serviceName && workspace.GetIsDeclared() {
			return true
		}
	}
	return false
}

func hasServiceSummary(services []*controllerv1.ServiceSummary, name string) bool {
	for _, service := range services {
		if service.GetName() == name && service.GetIsDeclared() {
			return true
		}
	}
	return false
}

func hasServiceInstance(instances []*controllerv1.ServiceInstanceSummary, serviceName, nodeID string) bool {
	for _, instance := range instances {
		if instance.GetServiceName() == serviceName && instance.GetNodeId() == nodeID && instance.GetIsDeclared() {
			return true
		}
	}
	return false
}

func hasContainerInfo(containers []*controllerv1.ContainerInfo, containerID string) bool {
	for _, container := range containers {
		if container.GetId() == containerID {
			return true
		}
	}
	return false
}

func hasOperationSummary(tasks []*controllerv1.OperationSummary, taskID string) bool {
	for _, item := range tasks {
		if item.GetOperationId() == taskID {
			return true
		}
	}
	return false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
