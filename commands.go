package medialibrary

import (
	"context"
	"flag"
	"path"
	"slices"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/storage"
)

// RegenerateCommand is medialibrary:regenerate, which generates the
// conversions of stored files again, such as after a conversion's size
// changed. It runs the conversions in the command rather than on the queue.
type RegenerateCommand struct {
	only        string
	ids         string
	onlyMissing bool
}

// Name returns medialibrary:regenerate.
func (*RegenerateCommand) Name() string { return "medialibrary:regenerate" }

// Description describes the command.
func (*RegenerateCommand) Description() string {
	return "Generate the conversions of stored media again"
}

// Arguments declares the optional model type argument.
func (*RegenerateCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "model", Description: "Only regenerate the media of this model type, such as product"},
	}
}

// Flags declares --only, --ids, and --only-missing.
func (c *RegenerateCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.only, "only", "", "Only generate these conversions, separated by commas")
	flags.StringVar(&c.ids, "ids", "", "Only regenerate the media with these IDs, separated by commas")
	flags.BoolVar(&c.onlyMissing, "only-missing", false, "Only generate conversions that haven't been generated")
}

// Run regenerates the conversions.
func (c *RegenerateCommand) Run(ctx context.Context, con *console.Console) error {
	l := From(ctx)
	query := model.Query[Media]()
	if len(con.Args) > 0 {
		query = query.WhereEq("model_type", con.Args[0])
	}
	if c.ids != "" {
		var ids []int64
		for _, field := range splitList(c.ids) {
			id, err := strconv.ParseInt(field, 10, 64)
			if err != nil {
				return console.Usagef("--ids takes media IDs separated by commas, not %q", field)
			}
			ids = append(ids, id)
		}
		query = query.WhereIn("id", ids)
	}
	only := splitList(c.only)

	count := 0
	for m, err := range query.LazyByID(ctx, 100) {
		if err != nil {
			return err
		}
		if !m.IsImage() {
			continue
		}
		var names []string
		for _, conversion := range l.cfg.conversions(m.ModelType, m.CollectionName) {
			if len(only) > 0 && !slices.Contains(only, conversion.Name) {
				continue
			}
			if c.onlyMissing && m.HasConversion(conversion.Name) {
				continue
			}
			names = append(names, conversion.Name)
		}
		if len(names) == 0 {
			continue
		}
		if err := l.perform(ctx, &m, names); err != nil {
			con.Errorf("Media %d: %v", m.ID, err)

			continue
		}
		count++
	}
	con.Successf("Regenerated the conversions of %d media items.", count)

	return nil
}

// CleanCommand is medialibrary:clean, which deletes files that no media row
// owns: directories of deleted media, and conversions that are no longer
// defined or no longer generated. It looks only at directories named with a
// number inside Config.Prefix on the disks that media rows use and on
// Config.Disk.
type CleanCommand struct {
	dryRun bool
}

// Name returns medialibrary:clean.
func (*CleanCommand) Name() string { return "medialibrary:clean" }

// Description describes the command.
func (*CleanCommand) Description() string {
	return "Delete stored files that no media item owns"
}

// Flags declares --dry-run.
func (c *CleanCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.dryRun, "dry-run", false, "List the files without deleting them")
}

// Run deletes the orphaned files.
func (c *CleanCommand) Run(ctx context.Context, con *console.Console) error {
	l := From(ctx)
	disks, err := model.Query[Media]().Distinct().Pluck[string](ctx, "disk")
	if err != nil {
		return err
	}
	conversionsDisks, err := model.Query[Media]().Distinct().Pluck[string](ctx, "conversions_disk")
	if err != nil {
		return err
	}
	names := slices.Compact(slices.Sorted(slices.Values(append(append(disks, conversionsDisks...), l.cfg.Disk))))

	removed := 0
	for _, name := range names {
		if !l.disks[name] {
			con.Warnf("Skipping the %s disk, which isn't configured.", name)

			continue
		}
		disk := storage.Use(name)
		for directory, err := range disk.Directories(ctx, l.cfg.Prefix) {
			if err != nil {
				return err
			}
			id, err := strconv.ParseInt(path.Base(directory), 10, 64)
			if err != nil {
				continue
			}
			m, err := model.Query[Media]().WhereEq("id", id).First(ctx)
			owned := err == nil && (name == m.Disk || name == m.ConversionsDisk)
			switch {
			case owned:
				n, err := c.cleanConversions(ctx, con, l, disk, name, m)
				if err != nil {
					return err
				}
				removed += n
			case err == nil || db.IsNotFound(err):
				c.report(con, "Deleting "+name+":"+directory)
				if !c.dryRun {
					if err := disk.DeleteDirectory(ctx, directory); err != nil {
						return err
					}
				}
				removed++
			default:
				return err
			}
		}
	}

	if c.dryRun {
		con.Infof("Found %d orphaned files and directories.", removed)
	} else {
		con.Successf("Deleted %d orphaned files and directories.", removed)
	}

	return nil
}

// cleanConversions deletes the files in m's conversions directory on the disk
// named name that aren't conversions m has.
func (c *CleanCommand) cleanConversions(ctx context.Context, con *console.Console, l *Library, disk *storage.Disk, name string, m Media) (int, error) {
	keep := map[string]bool{}
	if name == m.ConversionsDisk {
		for _, conversion := range l.cfg.conversions(m.ModelType, m.CollectionName) {
			if m.HasConversion(conversion.Name) {
				keep[l.path(m, conversion.Name)] = true
			}
		}
	}

	removed := 0
	for file, err := range disk.Files(ctx, l.conversionsDirectory(m)) {
		if err != nil {
			return removed, err
		}
		if keep[file] {
			continue
		}
		c.report(con, "Deleting "+name+":"+file)
		if !c.dryRun {
			if err := disk.Delete(ctx, file); err != nil {
				return removed, err
			}
		}
		removed++
	}

	return removed, nil
}

func (c *CleanCommand) report(con *console.Console, line string) {
	if c.dryRun {
		line = strings.Replace(line, "Deleting", "Would delete", 1)
	}
	con.Line(line)
}

// splitList splits a comma-separated flag into its trimmed, non-empty values.
func splitList(list string) []string {
	var values []string
	for value := range strings.SplitSeq(list, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}

	return values
}
