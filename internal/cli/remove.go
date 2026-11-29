package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func removeCmd() *cobra.Command {
	var here, yes bool
	cmd := &cobra.Command{
		Use:   "remove [folder]",
		Short: "Stop syncing a folder, on every client or only on this one",
		Long: `Stop syncing a folder, on every client or only on this one. No files are
deleted, on any client: only wipsync's history of the folder.

The folder is the one the current directory is in, unless another is given.
One that is not on this client can be named as "wipsync list" shows it, for
example Projects/Freelance/kadir/boxing-machine.

remove asks first, and says what goes: the folder's snapshots, master, and
the clients that have work master does not. It then deletes the folder's
master and all its snapshots, and stops syncing it here. Other clients stop
syncing it when they next read the repository, and wipsync watch tells them
so on the desktop. The space the snapshots took is freed by a restic prune.
Adding the folder again later starts it anew.

With --here the folder is only no longer synced on this client, and the
repository is not touched: other clients go on syncing it, and it can be
pulled here again.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := open(cmd)
			if err != nil {
				return err
			}
			arg := ""
			if len(args) == 1 {
				arg = args[0]
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			if here {
				f, err := a.Folder(arg)
				if err != nil {
					return err
				}
				dir := a.Data.Dir(f)
				if err := a.Untrack(f); err != nil {
					return err
				}
				fmt.Fprintf(out, "%s is no longer synced on this client; its files in %s are untouched\n", f, dir)
				fmt.Fprintf(out, "other clients still sync it; to sync it here again, move %s away and run wipsync pull %s\n", dir, f)
				return nil
			}

			if _, err := a.Client(); err != nil {
				return err
			}
			f, _, err := a.Resolve(arg)
			if err != nil {
				return err
			}
			plan, err := a.PlanRemove(ctx, f)
			if err != nil {
				return err
			}
			if !yes {
				p := newPrompter(ctx, cmd.InOrStdin(), out)
				if !p.interactive() {
					return errors.New("remove deletes the folder's history on every client; pass --yes to do it without asking")
				}
				fmt.Fprintf(out, "Remove %s from wipsync, on every client?\n", f)
				for _, l := range plan.Lines() {
					fmt.Fprintln(out, "  "+l)
				}
				ok, err := p.confirm("Remove it?", false)
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(out, "nothing removed")
					return nil
				}
			}
			res, err := a.Remove(ctx, f)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "removed %s from wipsync: deleted %s; restic prune frees their space\n", f, plural(res.Forgotten, "snapshot"))
			if res.Untracked {
				fmt.Fprintf(out, "its files in %s are untouched\n", plan.Dir)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&here, "here", false, "stop syncing it on this client only, and leave the repository as it is")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask first")
	return cmd
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
