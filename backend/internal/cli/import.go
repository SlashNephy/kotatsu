package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/edcb"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/edcbimport"
	"github.com/SlashNephy/kotatsu/internal/usecase/epgstation"
	"github.com/SlashNephy/kotatsu/internal/usecase/fileimport"
)

var (
	// errImportUserRequired は、インポートに --user が要ることを表す。
	errImportUserRequired = errors.New("--user is required to import; run with --dry-run to only see the plan")
	// errNoServices は、Kotatsu がまだチャンネルを同期していないことを表す。
	errNoServices = errors.New("kotatsu has no services yet; start kotatsu and let it sync the channels from the tuner server before importing")
	// errInvalidPoolMapping は、--pool の値が正しくないことを表す。
	errInvalidPoolMapping = errors.New("invalid --pool")
	// errSourcePassword は、インポート元の DB のパスワードの渡し方が正しくないことを表す。
	errSourcePassword = errors.New("invalid source password")
	// errInvalidPoolDirectory は、kotatsu import files の POOL:DIR が正しくないことを表す。
	errInvalidPoolDirectory = errors.New("invalid POOL:DIR")
)

// newImportCommand は kotatsu import を作る。loadConfig は、--config と環境変数から設定を読む。
// connect は、設定を読み、DB に接続する。dry run では DB に接続しない。
func newImportCommand(
	opts *Options,
	loadConfig func(ctx context.Context) (*config.Config, error),
	connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error),
) *cobra.Command {
	importCmd := &cobra.Command{
		Use:   "import",
		Short: "Import data from another recorder",
		Args:  cobra.NoArgs,
	}

	var (
		source   string
		instance string
		pools    []string
		dryRun   bool
		username string
	)
	epgstationCmd := &cobra.Command{
		Use:   "epgstation",
		Short: "Import rules, reserves, and recordings from an EPGStation database",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !dryRun && username == "" {
				return errImportUserRequired
			}

			// dry run では DB に接続しない。
			var (
				cfg  *config.Config
				pool *pgxpool.Pool
				err  error
			)
			if dryRun {
				cfg, err = loadConfig(cmd.Context())
			} else {
				cfg, pool, err = connect(cmd.Context())
			}
			if err != nil {
				return err
			}
			defer closePool(pool)
			poolMap, err := parsePoolMappings(pools, cfg.Storage.Pools)
			if err != nil {
				return err
			}
			source, err := sourceWithPassword(source, opts.LookupEnv)
			if err != nil {
				return err
			}
			snapshot, err := readEPGStation(cmd.Context(), source)
			if err != nil {
				return err
			}
			if dryRun {
				plan := epgstation.NewPlan(snapshot, &epgstation.PlanOptions{Now: opts.Clock.Now(), Pools: poolMap})

				return printImportPlan(cmd.OutOrStdout(), plan)
			}

			result, err := importEPGStation(cmd.Context(), opts, &cfg.Database, pool, snapshot, &epgstation.ApplyOptions{
				Pools: poolMap, UserID: uuid.Nil(), Instance: instance,
			}, username)
			if err != nil {
				return err
			}

			return printImportResult(cmd.OutOrStdout(), result)
		},
	}
	epgstationCmd.Flags().StringVar(&source, "source", "",
		"EPGStation database URL (mysql://user:password@host:3306/database or sqlite:///path/to/database.db); it is opened read-only. "+
			"The password can be given by "+sourceAuthEnv+" instead")
	epgstationCmd.Flags().StringArrayVar(&pools, "pool", []string{},
		"map an EPGStation recorded directory name to a Kotatsu storage pool ID, as NAME=POOL_ID (repeatable)")
	epgstationCmd.Flags().StringVar(&instance, "source-name", "",
		"a name that tells this EPGStation from another one you import from; data imported under a different name is never treated as already imported. "+
			"Always give the same name to the same EPGStation")
	epgstationCmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would be imported")
	epgstationCmd.Flags().StringVar(&username, "user", "", "the Kotatsu user recorded as the creator of the imported rules and reserves")
	_ = epgstationCmd.MarkFlagRequired("source")
	importCmd.AddCommand(epgstationCmd, newImportEDCBCommand(opts, connect), newImportFilesCommand(opts, connect))

	return importCmd
}

// newImportEDCBCommand は kotatsu import edcb を作る (#1503)。dry run でも、サービスと番組を取得するので DB に接続する。
// 書き込みは巻き戻すので、DB は変わらない。
func newImportEDCBCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	var (
		address  string
		instance string
		dryRun   bool
		username string
	)
	cmd := &cobra.Command{
		Use:   "edcb",
		Short: "Import automatic and manual reservations and the recorded history from EDCB (EpgTimerSrv)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !dryRun && username == "" {
				return errImportUserRequired
			}
			_, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)
			client, err := edcb.New(&edcb.Options{Address: address, DialTimeout: 0, RequestTimeout: 0, Dial: nil, StreamIdleTimeout: 0, Clock: opts.Clock})
			if err != nil {
				return err
			}
			snapshot, err := edcbimport.Read(cmd.Context(), client, opts.Logger, nil)
			if err != nil {
				return err
			}
			serviceIDs, err := sqlc.New(pool).ListServiceIDs(cmd.Context())
			if err != nil {
				return fmt.Errorf("failed to list services: %w", err)
			}
			if len(serviceIDs) == 0 {
				return errNoServices
			}
			userID := uuid.Nil()
			if username != "" {
				if userID, err = auth.UserIDByUsername(cmd.Context(), pool, username); err != nil {
					return err
				}
			}
			result, err := edcbimport.NewImporter(opts.Clock, audit.NewRecorder(opts.Clock)).Apply(cmd.Context(), pool, snapshot, &edcbimport.ApplyOptions{
				UserID: userID, DryRun: dryRun, Instance: instance,
			})
			if err != nil {
				return err
			}

			return printEDCBImportResult(cmd.OutOrStdout(), result, dryRun)
		},
	}
	cmd.Flags().StringVar(&instance, "source-name", "",
		"a name that tells this EDCB from another one you import from; data imported under a different name is never treated as already imported. "+
			"Always give the same name to the same EDCB")
	cmd.Flags().StringVar(&address, "address", "", "EpgTimerSrv TCP address (host:port; the port defaults to 4510)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would be imported; changes are rolled back")
	cmd.Flags().StringVar(&username, "user", "", "the Kotatsu user recorded as the creator of the imported rules and reserves")
	_ = cmd.MarkFlagRequired("address")

	return cmd
}

// newImportFilesCommand は kotatsu import files を作る (#1734)。保存先プールにある TS を、録画としてインポートする。
// dry run でも、サービスとインポートした記録を取得するので DB に接続する。書き込みは巻き戻すので、DB は変わらない。
func newImportFilesCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	var (
		dryRun   bool
		username string
		minAge   time.Duration
	)
	cmd := &cobra.Command{
		Use:   "files POOL:DIR",
		Short: "Import TS files (.ts, .m2ts) in a storage pool as recordings",
		Long: "Import 188-byte-packet TS files (.ts, .m2ts) under DIR in the storage pool POOL as recordings. " +
			"The service, the program, and the recorded time are read from the PAT, PMT, SDT, EIT[p/f], and TOT in the file. " +
			"Files of services that Kotatsu does not have, Blu-ray (BDAV) .m2ts files, files whose names are not valid UTF-8, and files modified recently are skipped. " +
			"Directories without the read permission are also skipped and listed in the result. " +
			"Deleting an imported recording keeps the file. Run this where the pool is mounted. DIR may be empty to import the whole pool.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dryRun && username == "" {
				return errImportUserRequired
			}
			poolID, dir, ok := strings.Cut(args[0], ":")
			if !ok || poolID == "" {
				return fmt.Errorf("%w %q: must be POOL:DIR", errInvalidPoolDirectory, args[0])
			}
			cfg, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)
			if _, ok := cfg.Storage.Pools[poolID]; !ok {
				return fmt.Errorf("%w %q: pool %q is not configured (configured pools: %s)",
					errInvalidPoolDirectory, args[0], poolID, strings.Join(slices.Sorted(maps.Keys(cfg.Storage.Pools)), ", "))
			}
			serviceIDs, err := sqlc.New(pool).ListServiceIDs(cmd.Context())
			if err != nil {
				return fmt.Errorf("failed to list services: %w", err)
			}
			if len(serviceIDs) == 0 {
				return errNoServices
			}
			userID := uuid.Nil()
			if username != "" {
				if userID, err = auth.UserIDByUsername(cmd.Context(), pool, username); err != nil {
					return err
				}
			}
			inserter, err := jobs.NewClient(pool, opts.Logger, &jobs.Options{PollOnly: cfg.Database.Pooler, Workers: nil, PeriodicJobs: nil, Middleware: nil})
			if err != nil {
				return err
			}
			importer := fileimport.NewImporter(opts.Clock, audit.NewRecorder(opts.Clock), inserter, storeOf(cfg))
			result, err := importer.Apply(cmd.Context(), pool, &fileimport.Options{
				PoolID: poolID, Dir: dir, UserID: userID, MinAge: minAge, DryRun: dryRun,
			})
			if err != nil {
				return err
			}

			return printFilesImportResult(cmd.OutOrStdout(), result, dryRun)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would be imported; changes are rolled back")
	cmd.Flags().StringVar(&username, "user", "", "the Kotatsu user recorded in the audit log as the one who imported the files")
	cmd.Flags().DurationVar(&minAge, "min-age", fileimport.DefaultMinAge, "skip files modified within this duration, which may still be being written")

	return cmd
}

// printFilesImportResult は、プールの TS のインポートの結果をテーブルにして w に書く。
func printFilesImportResult(w io.Writer, result *fileimport.Result, dryRun bool) error {
	title, verb := "TS file import result", "Imported"
	if dryRun {
		title, verb = "TS file import plan (dry run; nothing was written)", "Would import"
	}
	lines := []string{
		title,
		"",
		fmt.Sprintf("%s\t%d", verb, len(result.Imported)),
		fmt.Sprintf("Already imported\t%d", result.AlreadyImported),
		fmt.Sprintf("Already recording files\t%d", result.AlreadyRecorded),
		fmt.Sprintf("Skipped\t%d", len(result.Skipped)),
	}
	if len(result.UnreadableDirs) > 0 {
		lines = append(lines, fmt.Sprintf("Unreadable directories\t%d", len(result.UnreadableDirs)))
	}
	if len(result.Imported) > 0 {
		lines = append(lines, "", verb, "  PATH\tSERVICE\tSTART\tNAME")
		for _, f := range result.Imported {
			lines = append(lines, fmt.Sprintf("  %s\t%s\t%s\t%s", f.Path, f.ServiceName, f.StartAt.Format(time.RFC3339), f.Name))
		}
	}
	for _, section := range []struct {
		title   string
		skipped []*fileimport.Skipped
	}{
		{title: "Skipped", skipped: result.Skipped},
		{title: "Unreadable directories (the files in them were not checked)", skipped: result.UnreadableDirs},
	} {
		if len(section.skipped) == 0 {
			continue
		}
		lines = append(lines, "", section.title, "  PATH\tREASON")
		for _, s := range section.skipped {
			name := s.Path
			if !utf8.ValidString(name) {
				// 端末で読めないバイトを、エスケープして出す。
				name = strconv.Quote(name)
			}
			lines = append(lines, fmt.Sprintf("  %s\t%s", name, s.Reason))
		}
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, line := range lines {
		if _, err := fmt.Fprintln(tw, line); err != nil {
			return fmt.Errorf("failed to print the import result: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("failed to print the import result: %w", err)
	}

	return nil
}

// printEDCBImportResult は、EDCB からのインポートの結果をテーブルにして w に書く。
func printEDCBImportResult(w io.Writer, result *edcbimport.Result, dryRun bool) error {
	skipped := map[string]int{}
	for _, s := range result.Skipped {
		skipped[s.Kind]++
	}
	title := "EDCB import result"
	if dryRun {
		title = "EDCB import plan (dry run; nothing was written)"
	}
	kinds := []struct{ kind, label string }{
		{edcbimport.KindRecordedHistory, "recorded history"},
		{edcbimport.KindRule, "keyword reservations"},
		{edcbimport.KindReserve, "reservations"},
	}
	labels := map[string]string{}
	lines := []string{title, "", "KIND\tIMPORTED\tALREADY IMPORTED\tSKIPPED"}
	for _, k := range kinds {
		labels[k.kind] = k.label
		lines = append(lines, fmt.Sprintf("%s\t%d\t%d\t%d", k.label, result.Imported[k.kind], result.AlreadyImported[k.kind], skipped[k.kind]))
	}
	if result.SkippedAutoReserves > 0 {
		lines = append(lines, "", fmt.Sprintf("%d reservations made by keyword reservations were skipped; the imported rules make them again", result.SkippedAutoReserves))
	}
	if len(result.Skipped) > 0 {
		lines = append(lines, "", "Skipped", "  KIND\tID\tREASON")
		for _, s := range result.Skipped {
			lines = append(lines, fmt.Sprintf("  %s\t%d\t%s", labels[s.Kind], s.SourceID, s.Reason))
		}
	}
	mismatched := make([]string, 0, len(result.Mismatched))
	for _, m := range result.Mismatched {
		mismatched = append(mismatched, fmt.Sprintf("  %s\t%d", labels[m.Kind], m.SourceID))
	}
	lines = append(lines, mismatchLines("EDCB", mismatched)...)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, line := range lines {
		if _, err := fmt.Fprintln(tw, line); err != nil {
			return fmt.Errorf("failed to print the import result: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("failed to print the import result: %w", err)
	}

	return nil
}

// mismatchLines は、前に同じ ID でインポートしたものと局か開始が違うデータがあるときの警告を返す (#3300)。rows は、そのデータの行。
func mismatchLines(software string, rows []string) []string {
	if len(rows) == 0 {
		return []string{}
	}

	return append([]string{
		"",
		fmt.Sprintf("Warning: %d items were not imported because their IDs were already imported, but they are on a different service or start at a different time.", len(rows)),
		fmt.Sprintf("If this is not the %s you imported from before, run again with --source-name NAME to import them.", software),
		"  KIND\tID",
	}, rows...)
}

// sourceAuthEnv は、インポート元の DB のパスワードを渡す環境変数。
// パスワードを URL に書くと、記号をエスケープする必要があり、プロセスの一覧にも見えるので、環境変数でも渡せるようにする。
const sourceAuthEnv = "KOTATSU_IMPORT_SOURCE_PASSWORD"

// sourceWithPassword は、sourceAuthEnv があれば、そのパスワードを source の URL に入れる。
// URL にもパスワードがあると、どちらを使うか分からないので拒む。
func sourceWithPassword(source string, lookupEnv config.LookupEnv) (string, error) {
	password, ok := lookupEnv(sourceAuthEnv)
	if !ok || password == "" {
		return source, nil
	}
	u, err := url.Parse(source)
	if err != nil {
		// url.Parse のエラーは、URL の全文や、読めなかったポートのような一部を含む。URL はパスワードを含みうるので、理由をマスクする。
		return "", fmt.Errorf("%w: the source URL is malformed", errSourcePassword)
	}
	if u.Scheme == "sqlite" {
		return "", fmt.Errorf("%w: %s is not used for sqlite", errSourcePassword, sourceAuthEnv)
	}
	if u.User == nil || u.User.Username() == "" {
		return "", fmt.Errorf("%w: the source URL must have a user name to use %s", errSourcePassword, sourceAuthEnv)
	}
	if _, set := u.User.Password(); set {
		return "", fmt.Errorf("%w: the source URL already has a password; remove it or unset %s", errSourcePassword, sourceAuthEnv)
	}
	u.User = url.UserPassword(u.User.Username(), password)

	return u.String(), nil
}

// readEPGStation は、EPGStation の DB を読み取り専用で開き、インポートするデータを読む。
func readEPGStation(ctx context.Context, source string) (*epgstation.Snapshot, error) {
	src, err := epgstation.Open(ctx, source)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = src.Close()
	}()

	return src.Read(ctx)
}

// importEPGStation は、snapshot を Kotatsu にインポートする。チャンネルを同期する前は、どのデータもインポートできないので拒む。
// インポートした録画を解析するジョブは、nekonote が実行する。
func importEPGStation(
	ctx context.Context, opts *Options, db *config.Database, pool *pgxpool.Pool,
	snapshot *epgstation.Snapshot, applyOpts *epgstation.ApplyOptions, username string,
) (*epgstation.Result, error) {
	serviceIDs, err := sqlc.New(pool).ListServiceIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	if len(serviceIDs) == 0 {
		return nil, errNoServices
	}
	if applyOpts.UserID, err = auth.UserIDByUsername(ctx, pool, username); err != nil {
		return nil, err
	}

	inserter, err := jobs.NewClient(pool, opts.Logger, &jobs.Options{PollOnly: db.Pooler, Workers: nil, PeriodicJobs: nil, Middleware: nil})
	if err != nil {
		return nil, err
	}

	return epgstation.NewImporter(opts.Clock, audit.NewRecorder(opts.Clock), inserter).Apply(ctx, pool, snapshot, applyOpts)
}

// parsePoolMappings は、--pool の NAME=POOL_ID を対応にする。POOL_ID は設定にあるプールでなければならない。
func parsePoolMappings(values []string, configured map[string]string) (map[string]string, error) {
	mappings := map[string]string{}
	for _, value := range values {
		name, poolID, ok := strings.Cut(value, "=")
		if !ok || name == "" || poolID == "" {
			return nil, fmt.Errorf("%w %q: must be NAME=POOL_ID", errInvalidPoolMapping, value)
		}
		if _, ok := configured[poolID]; !ok {
			return nil, fmt.Errorf("%w %q: pool %q is not configured (configured pools: %s)",
				errInvalidPoolMapping, value, poolID, strings.Join(slices.Sorted(maps.Keys(configured)), ", "))
		}
		if _, ok := mappings[name]; ok {
			return nil, fmt.Errorf("%w %q: directory %q is mapped more than once", errInvalidPoolMapping, value, name)
		}
		mappings[name] = poolID
	}

	return mappings, nil
}

// printImportPlan は、インポートの計画をテーブルにして w に書く。
func printImportPlan(w io.Writer, plan *epgstation.Plan) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	lines := []string{
		"EPGStation import plan (dry run)",
		"",
		fmt.Sprintf("Rules\t%d", plan.Rules),
		fmt.Sprintf("Manual reserves (program)\t%d", plan.ProgramReserves),
		fmt.Sprintf("Manual reserves (time)\t%d", plan.TimeReserves),
		fmt.Sprintf("Recordings\t%d", plan.Recordings),
		fmt.Sprintf("  TS files\t%d", plan.TSFiles),
		fmt.Sprintf("  Other files\t%d", plan.OtherFiles),
		fmt.Sprintf("  Drop logs\t%d", plan.DropLogs),
		fmt.Sprintf("Recorded histories\t%d", plan.Histories),
		fmt.Sprintf("Tags\t%d", plan.Tags),
		"",
		"Skipped",
		fmt.Sprintf("  Rules without a keyword, channel, genre, or mark\t%d", plan.UnconditionedRules),
		fmt.Sprintf("  Manual reserves already started\t%d", plan.StartedReserves),
		fmt.Sprintf("  Recordings in progress\t%d", plan.RecordingsInProgress),
	}
	if len(plan.UnmappedDirectories) > 0 {
		lines = append(lines,
			"",
			"Recorded directories without a storage pool (map them with --pool NAME=POOL_ID)",
			"  NAME\tFILES\tRULES\tRESERVES",
		)
		for _, dir := range plan.UnmappedDirectories {
			lines = append(lines, fmt.Sprintf("  %s\t%d\t%d\t%d", dir.Name, dir.Files, dir.Rules, dir.Reserves))
		}
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(tw, line); err != nil {
			return fmt.Errorf("failed to print the import plan: %w", err)
		}
	}

	if err := tw.Flush(); err != nil {
		return fmt.Errorf("failed to print the import plan: %w", err)
	}

	return nil
}

// importKinds は、インポートの結果に出すデータの種類と、その見出し。インポートする順に並べる。
func importKinds() []struct {
	kind  epgstation.Kind
	label string
} {
	return []struct {
		kind  epgstation.Kind
		label string
	}{
		{epgstation.KindRule, "Rules"},
		{epgstation.KindReserve, "Manual reserves"},
		{epgstation.KindRecorded, "Recordings"},
		{epgstation.KindRecordedHistory, "Recorded histories"},
	}
}

// printImportResult は、インポートの結果をテーブルにして w に書く。
func printImportResult(w io.Writer, result *epgstation.Result) error {
	skipped := map[epgstation.Kind]int{}
	for _, s := range result.Skipped {
		skipped[s.Kind]++
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	lines := []string{
		"EPGStation import result",
		"",
		"KIND\tIMPORTED\tALREADY IMPORTED\tSKIPPED",
	}
	labels := map[epgstation.Kind]string{}
	for _, k := range importKinds() {
		labels[k.kind] = k.label
		lines = append(lines, fmt.Sprintf("%s\t%d\t%d\t%d", k.label, result.Imported[k.kind], result.AlreadyImported[k.kind], skipped[k.kind]))
	}
	if len(result.Skipped) > 0 {
		lines = append(lines, "", "Skipped", "  KIND\tID\tREASON")
		for _, s := range result.Skipped {
			lines = append(lines, fmt.Sprintf("  %s\t%d\t%s", labels[s.Kind], s.SourceID, s.Reason))
		}
	}
	mismatched := make([]string, 0, len(result.Mismatched))
	for _, m := range result.Mismatched {
		mismatched = append(mismatched, fmt.Sprintf("  %s\t%d", labels[m.Kind], m.SourceID))
	}
	lines = append(lines, mismatchLines("EPGStation", mismatched)...)
	for _, line := range lines {
		if _, err := fmt.Fprintln(tw, line); err != nil {
			return fmt.Errorf("failed to print the import result: %w", err)
		}
	}

	if err := tw.Flush(); err != nil {
		return fmt.Errorf("failed to print the import result: %w", err)
	}

	return nil
}
