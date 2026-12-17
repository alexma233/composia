package cli

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/version"
	"github.com/spf13/cobra"
)

func newRootCommand(application *app) *cobra.Command {
	root := &cobra.Command{
		Use:           "composia",
		Short:         "Manage Composia services and controller resources",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return application.cfg.validate()
		},
		RunE: missingCommand,
	}
	root.SetOut(application.out)
	root.SetErr(application.errOut)
	root.CompletionOptions.DisableNoDescFlag = true
	root.CompletionOptions.DisableDescriptions = true
	root.SetHelpCommand(&cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		RunE: func(_ *cobra.Command, args []string) error {
			bindTarget(root, args)
			cmd, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
			}
			cmd.InitDefaultHelpFlag()
			return cmd.Help()
		},
	})

	cfg := &application.cfg
	*cfg = globalConfig{}
	flags := root.PersistentFlags()
	flags.StringVar(&cfg.addr, "addr", "", "controller base URL")
	flags.StringVar(&cfg.token, "token", "", "controller access token (mutually exclusive with --token-file)")
	flags.StringVar(&cfg.tokenFile, "token-file", "", "controller access token file (mutually exclusive with --token)")
	flags.StringArrayVar(&cfg.headerValues, "header", nil, "custom controller header, repeatable as \"Name: value\"")
	flags.StringVar(&cfg.output, "output", outputModeHuman, "output mode: human, json, terse")
	flags.BoolFunc("json", "print protobuf JSON for unary RPCs", func(value string) error {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "t", "true", "y", "yes":
			cfg.json = true
		case "0", "f", "false", "n", "no":
			cfg.json = false
		default:
			return fmt.Errorf("invalid boolean value %q for --json", value)
		}
		return nil
	})

	root.AddCommand(application.configCommand(), &cobra.Command{
		Use: "version", Short: "Print CLI version", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), version.Value)
			return err
		},
	})
	for _, cmd := range []*cobra.Command{
		application.serviceCommand(),
		application.taskCommand(),
		application.nodeCommand(),
		application.backupCommand(),
		application.repoCommand(),
		application.systemCommand(),
		application.instanceCommand(),
		application.rusticCommand(),
		application.dockerCommand(dockerContainer),
		application.dockerCommand(dockerNetwork),
		application.dockerCommand(dockerVolume),
		application.dockerCommand(dockerImage),
	} {
		cmd.PersistentPreRunE = func(_ *cobra.Command, _ []string) error {
			return application.prepareController()
		}
		root.AddCommand(cmd)
	}
	return root
}

func (cfg *globalConfig) validate() error {
	if cfg.token != "" && cfg.tokenFile != "" {
		return errors.New("--token and --token-file are mutually exclusive")
	}
	headers, err := parseHeaderFlagValues(cfg.headerValues)
	if err != nil {
		return err
	}
	cfg.headers = headers
	switch mode := strings.TrimSpace(cfg.output); mode {
	case "":
		cfg.output = outputModeHuman
	case outputModeHuman, outputModeJSON, outputModeTerse:
		cfg.output = mode
	default:
		return fmt.Errorf("unknown output mode %q", cfg.output)
	}
	if cfg.json {
		cfg.output = outputModeJSON
	}
	return nil
}

func (application *app) prepareController() error {
	if err := application.cfg.validate(); err != nil {
		return err
	}
	if application.client != nil {
		return nil
	}
	return application.configureClient()
}

func group(use, short string, children ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, Args: missingCommand, RunE: missingCommand}
	cmd.AddCommand(children...)
	return cmd
}

func missingCommand(cmd *cobra.Command, args []string) error {
	if cmd.Hidden {
		cmd = cmd.Parent()
	}
	if len(args) > 0 {
		return fmt.Errorf("unknown %s command %q", cmd.Name(), args[0])
	}
	if err := cmd.Help(); err != nil {
		return err
	}
	if !cmd.HasParent() {
		return errors.New("missing command")
	}
	return fmt.Errorf("missing %s command", cmd.Name())
}

func command(use, short string, validate cobra.PositionalArgs) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return fmt.Errorf("usage: %s", cmd.UseLine())
		}
		return nil
	}}
}

// A target occupies a command position, but its name comes from the invocation.
func addTarget(parent, target *cobra.Command) {
	target.Hidden = true
	placeholder := target.Use
	// "help service up" and "service up --help" describe the action without a target.
	target.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == target {
			if action, _, _ := target.Find([]string{target.Use}); action != target {
				target.Use = placeholder
				action.InitDefaultHelpFlag()
				cmd = action
			}
		}
		parent.HelpFunc()(cmd, args)
	})
	parent.AddCommand(target)
	var actions strings.Builder
	fmt.Fprintf(&actions, "%s\n\nActions for %s:", parent.Short, target.Name())
	for _, action := range target.Commands() {
		fmt.Fprintf(&actions, "\n  %-14s %s", action.Name(), action.Short)
	}
	parent.Long = actions.String()
}

// Only locate the wildcard. Cobra parses all flag values on the selected command.
func bindTarget(root *cobra.Command, args []string) {
	if len(args) > 1 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd) {
		args = args[1 : len(args)-1]
	}
	parent, rest, err := root.Find(args)
	if err != nil {
		return
	}
	for _, target := range parent.Commands() {
		if !strings.HasPrefix(target.Use, "<") {
			continue
		}
		for i := 0; i < len(rest); i++ {
			arg := rest[i]
			if arg == "--" {
				break
			}
			if strings.HasPrefix(arg, "-") {
				if f := root.PersistentFlags().Lookup(strings.TrimPrefix(arg, "--")); f != nil && f.NoOptDefVal == "" {
					i++
				}
				continue
			}
			target.Use = arg
			if target.Name() != arg {
				target.Aliases = []string{arg}
			}
			return
		}
	}
}

func (application *app) complete(values ...func() []string) cobra.CompletionFunc {
	return func(_ *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= len(values) || application.prepareController() != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return filterCompletions(values[len(args)](), prefix), cobra.ShellCompDirectiveNoFileComp
	}
}

func completeConfigKeys(_ *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return filterCompletions([]string{cliConfigKeyAddr, cliConfigKeyToken, cliConfigKeyTokenFile, cliConfigKeyTokenKeyring}, prefix), cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

func filterCompletions(values []string, prefix string) []string {
	seen := make(map[string]bool, len(values))
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] || !strings.HasPrefix(value, prefix) {
			continue
		}
		seen[value] = true
		filtered = append(filtered, value)
	}
	sort.Strings(filtered)
	return filtered
}

func (application *app) completeServiceNames() []string {
	response, err := application.client.services.ListServices(application.ctx, &controllerv1.ListServicesRequest{PageSize: 200, Page: 1})
	if err != nil {
		return nil
	}
	services := response.GetServices()
	values := make([]string, 0, len(services))
	for _, service := range services {
		values = append(values, service.GetName())
	}
	return values
}

func (application *app) completeNodeIDs() []string {
	response, err := application.client.nodes.ListNodes(application.ctx, &controllerv1.ListNodesRequest{})
	if err != nil {
		return nil
	}
	nodes := response.GetNodes()
	values := make([]string, 0, len(nodes))
	for _, node := range nodes {
		values = append(values, node.GetNodeId())
	}
	return values
}

func (application *app) completeTaskIDs() []string {
	response, err := application.client.tasks.ListOperations(application.ctx, &controllerv1.ListOperationsRequest{PageSize: 100, Page: 1})
	if err != nil {
		return nil
	}
	tasks := response.GetOperations()
	values := make([]string, 0, len(tasks))
	for _, task := range tasks {
		values = append(values, task.GetOperationId())
	}
	return values
}
