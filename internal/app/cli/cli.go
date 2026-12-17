package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	envControllerAddr    = "COMPOSIA_CONTROLLER_ADDR"
	envAccessToken       = "COMPOSIA_ACCESS_TOKEN"
	envControllerHeaders = "COMPOSIA_CONTROLLER_HEADERS"
	actionUpdate         = "update"
	actionRestart        = "restart"
)

const (
	outputModeHuman = "human"
	outputModeJSON  = "json"
	outputModeTerse = "terse"
)

type globalConfig struct {
	addr         string
	token        string
	tokenFile    string
	headers      map[string]string
	output       string
	json         bool
	headerValues []string
}

type app struct {
	ctx    context.Context
	out    io.Writer
	errOut io.Writer
	cfg    globalConfig
	client *controllerClient
}

type controllerClient struct {
	system           controllerv1connect.SystemServiceClient
	controllerConfig controllerv1connect.ControllerConfigServiceClient
	services         controllerv1connect.ServiceQueryServiceClient
	serviceCommands  controllerv1connect.ServiceCommandServiceClient
	instances        controllerv1connect.ServiceInstanceServiceClient
	tasks            controllerv1connect.OperationServiceClient
	backupQueries    controllerv1connect.BackupQueryServiceClient
	backupCommands   controllerv1connect.BackupCommandServiceClient
	nodes            controllerv1connect.NodeQueryServiceClient
	nodeCommands     controllerv1connect.NodeMaintenanceServiceClient
	docker           controllerv1connect.DockerQueryServiceClient
	dockerCommands   controllerv1connect.DockerCommandServiceClient
	repos            controllerv1connect.RepoQueryServiceClient
	repoCommands     controllerv1connect.RepoCommandServiceClient
}

// Run executes the user-facing CLI command surface.
func Run(ctx context.Context, args []string, out io.Writer, errOut io.Writer) error {
	application := &app{ctx: ctx, out: out, errOut: errOut}
	return application.execute(args...)
}

func (application *app) execute(args ...string) error {
	root := newRootCommand(application)
	args = append([]string{}, args...)
	// The former Go flag parser accepted single-dash long options before the command.
	for i := 0; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		flag := root.PersistentFlags().Lookup(name)
		if flag == nil {
			break
		}
		if !strings.HasPrefix(args[i], "--") {
			args[i] = "-" + args[i]
		}
		if !inline && flag.NoOptDefVal == "" {
			i++
		}
	}
	bindTarget(root, args)
	root.SetArgs(args)
	if err := root.ExecuteContext(application.ctx); err != nil {
		if strings.Contains(err.Error(), "unknown command") {
			root.SetOut(application.errOut)
			_ = root.Help()
		}
		return err
	}
	return nil
}

func PrintUsage(w io.Writer) {
	_ = PrintCommandUsage(w, nil)
}

func PrintCommandUsage(w io.Writer, args []string) error {
	return Run(context.Background(), append([]string{"help"}, args...), w, io.Discard)
}

func (application *app) configureClient() error {
	cfg := application.cfg
	localConfig, err := loadCLIConfig()
	if err != nil {
		return err
	}
	if cfg.addr == "" {
		cfg.addr = os.Getenv(envControllerAddr)
	}
	if cfg.addr == "" {
		cfg.addr = localConfig[cliConfigKeyAddr]
	}
	envHeaders, err := parseHeadersJSON(os.Getenv(envControllerHeaders))
	if err != nil {
		return err
	}
	cfg.headers, err = mergeStaticHeaders(envHeaders, cfg.headers)
	if err != nil {
		return err
	}
	if cfg.token == "" && cfg.tokenFile != "" {
		content, err := os.ReadFile(cfg.tokenFile)
		if err != nil {
			return fmt.Errorf("read token file %q: %w", cfg.tokenFile, err)
		}
		cfg.token = strings.TrimSpace(string(content))
	}
	if cfg.token == "" {
		cfg.token = os.Getenv(envAccessToken)
	}
	if cfg.token == "" && cfg.tokenFile == "" {
		cfg.token = localConfig[cliConfigKeyToken]
	}
	if cfg.token == "" && cfg.tokenFile == "" {
		cfg.tokenFile = localConfig[cliConfigKeyTokenFile]
	}
	if cfg.token == "" && cfg.tokenFile == "" && localConfig[cliConfigKeyTokenKeyring] != "" {
		content, err := readCLIKeyringToken(localConfig[cliConfigKeyTokenKeyring])
		if err != nil {
			return fmt.Errorf("read controller access token from system keyring %q: %w", localConfig[cliConfigKeyTokenKeyring], err)
		}
		cfg.token = strings.TrimSpace(content)
	}
	if cfg.token == "" && cfg.tokenFile != "" {
		content, err := os.ReadFile(cfg.tokenFile)
		if err != nil {
			return fmt.Errorf("read token file %q: %w", cfg.tokenFile, err)
		}
		cfg.token = strings.TrimSpace(string(content))
	}
	if strings.TrimSpace(cfg.addr) == "" {
		path, pathErr := cliConfigPath()
		if pathErr != nil {
			return pathErr
		}
		return fmt.Errorf("controller address is required: pass --addr, set addr in %s, or set %s", path, envControllerAddr)
	}
	if strings.TrimSpace(cfg.token) == "" {
		path, pathErr := cliConfigPath()
		if pathErr != nil {
			return pathErr
		}
		return fmt.Errorf("controller access token is required: pass --token, pass --token-file, run composia config set-token, set token/token_file/token_keyring in %s, or set %s", path, envAccessToken)
	}

	baseURL := rpcutil.JoinBaseURL(cfg.addr, rpcutil.ControllerAPIBasePath)
	customHeaders, err := rpcutil.NewStaticHeadersInterceptor(cfg.headers)
	if err != nil {
		return err
	}
	source, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "cli"})
	if err != nil {
		return err
	}
	client := connect.NewClient(connecthttp.NewTransport(http.DefaultClient, baseURL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(strings.TrimSpace(cfg.token)), source, customHeaders)
	application.cfg = cfg
	application.client = &controllerClient{
		system:           controllerv1connect.NewSystemServiceClient(client),
		controllerConfig: controllerv1connect.NewControllerConfigServiceClient(client),
		services:         controllerv1connect.NewServiceQueryServiceClient(client),
		serviceCommands:  controllerv1connect.NewServiceCommandServiceClient(client),
		instances:        controllerv1connect.NewServiceInstanceServiceClient(client),
		tasks:            controllerv1connect.NewOperationServiceClient(client),
		backupQueries:    controllerv1connect.NewBackupQueryServiceClient(client),
		backupCommands:   controllerv1connect.NewBackupCommandServiceClient(client),
		nodes:            controllerv1connect.NewNodeQueryServiceClient(client),
		nodeCommands:     controllerv1connect.NewNodeMaintenanceServiceClient(client),
		docker:           controllerv1connect.NewDockerQueryServiceClient(client),
		dockerCommands:   controllerv1connect.NewDockerCommandServiceClient(client),
		repos:            controllerv1connect.NewRepoQueryServiceClient(client),
		repoCommands:     controllerv1connect.NewRepoCommandServiceClient(client),
	}
	return nil
}

func (application *app) printMessage(message proto.Message) error {
	if !application.isJSONOutput() {
		return fmt.Errorf("human output is not implemented for %T", message)
	}
	data, err := protojson.MarshalOptions{Multiline: true, Indent: "  ", UseProtoNames: true}.Marshal(message)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(application.out, string(data))
	return err
}

func (application *app) printTaskAction(response *controllerv1.OperationActionResponse) error {
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	return application.writeKV([][2]string{
		{"attempt_id", response.GetAttemptId()},
		{"operation_id", response.GetOperationId()},
		{"status", taskStatusText(response.GetStatus())},
		{"repo_revision", response.GetRepoRevision()},
	})
}

func (application *app) printServiceAction(response *controllerv1.RunServiceActionResponse) error {
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	tasks := response.GetAttempts()
	if len(tasks) == 1 {
		if err := application.printTaskAction(tasks[0]); err != nil {
			return err
		}
	} else {
		if err := application.writeKV([][2]string{{"task_count", strconv.Itoa(len(tasks))}}); err != nil {
			return err
		}
		rows := make([][]string, 0, len(tasks))
		for _, task := range tasks {
			rows = append(rows, []string{task.GetAttemptId(), taskStatusText(task.GetStatus()), task.GetRepoRevision(), task.GetOperationId()})
		}
		if err := application.writeTable([]string{"ATTEMPT ID", "STATUS", "REPO REVISION", "OPERATION ID"}, rows); err != nil {
			return err
		}
	}
	if response.GetRepoWrite() == nil {
		return nil
	}
	return application.writeKV([][2]string{
		{"commit_id", response.GetRepoWrite().GetCommitId()},
		{"sync_status", response.GetRepoWrite().GetSyncStatus()},
		{"push_error", response.GetRepoWrite().GetPushError()},
		{"last_successful_pull_at", response.GetRepoWrite().GetLastSuccessfulPullAt()},
	})
}

func (application *app) isJSONOutput() bool {
	return application.cfg.output == outputModeJSON
}

func (application *app) isTerseOutput() bool {
	return application.cfg.output == outputModeTerse
}

func addPageFlags(cmd *cobra.Command) (pageSize, page *uint32) {
	return cmd.Flags().Uint32("page-size", 50, "page size"), cmd.Flags().Uint32("page", 1, "1-based page number")
}

func addMessageFlag(cmd *cobra.Command) *string {
	return cmd.Flags().String("message", "", "commit message")
}

func addFilterFlags(cmd *cobra.Command, name string) (*stringListFlag, *stringListFlag) {
	var include, exclude stringListFlag
	cmd.Flags().Var(&include, name, name+" filter; repeat or comma-separate")
	cmd.Flags().Var(&exclude, "exclude-"+name, name+" exclusion; repeat or comma-separate")
	return &include, &exclude
}

type stringListFlag []string

func (values *stringListFlag) String() string {
	return strings.Join(*values, ",")
}

func (values *stringListFlag) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*values = append(*values, part)
		}
	}
	return nil
}

func (values *stringListFlag) Type() string {
	return "stringSlice"
}

func parseHeaderFlagValues(values []string) (map[string]string, error) {
	headers := make(map[string]string, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		name, headerValue, ok := strings.Cut(value, ":")
		if !ok {
			return nil, fmt.Errorf("custom header %q must use Name: value", value)
		}
		headers[strings.TrimSpace(name)] = strings.TrimSpace(headerValue)
	}
	return rpcutil.NormalizeStaticHeaders(headers)
}

func parseHeadersJSON(value string) (map[string]string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return map[string]string{}, nil
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(value), &headers); err != nil {
		return nil, fmt.Errorf("parse %s: %w", envControllerHeaders, err)
	}
	return rpcutil.NormalizeStaticHeaders(headers)
}

func mergeStaticHeaders(left, right map[string]string) (map[string]string, error) {
	merged := make(map[string]string, len(left)+len(right))
	for name, value := range left {
		merged[name] = value
	}
	for name, value := range right {
		merged[name] = value
	}
	return rpcutil.NormalizeStaticHeaders(merged)
}

func staticHTTPHeaders(headers map[string]string) http.Header {
	result := make(http.Header, len(headers))
	for name, value := range headers {
		result.Set(name, value)
	}
	return result
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func uintText(value uint32) string {
	return strconv.FormatUint(uint64(value), 10)
}

func uint64Text(value uint64) string {
	return strconv.FormatUint(value, 10)
}

func int64Text(value int64) string {
	return strconv.FormatInt(value, 10)
}

func addBoolFlag(cmd *cobra.Command, name, short, usage string) *bool {
	flags := cmd.Flags()
	value := flags.BoolP(name, short, false, usage)
	// The previous parser also accepted --y and --t in scripts.
	flags.VarPF(flags.Lookup(name).Value, short, "", "").Hidden = true
	return value
}

func addYesFlag(cmd *cobra.Command) *bool {
	return addBoolFlag(cmd, "yes", "y", "skip confirmation prompt")
}

func (application *app) confirmDestructive(warn string, yes *bool) error {
	if yes != nil && *yes {
		return nil
	}
	if _, err := fmt.Fprintf(application.errOut, "%s\n\nContinue? [y/N]: ", warn); err != nil {
		return fmt.Errorf("write confirmation prompt: %w", err)
	}
	fd := int(os.Stdin.Fd()) //nolint:gosec
	if !term.IsTerminal(fd) {
		return errors.New("stdin is not a terminal; use --yes to skip confirmation")
	}
	reader := bufio.NewReader(os.Stdin)
	response, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read confirmation: %w", err)
	}
	if strings.ToLower(strings.TrimSpace(response)) != "y" {
		return errors.New("operation cancelled")
	}
	return nil
}
