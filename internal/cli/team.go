package cli

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/inbox"
	"github.com/MateoV101/shadowsync-cli/internal/team"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func cmdTeamStatus(args []string) error {
	fs := newFlags("team status")
	since := fs.Duration("since", 6*time.Hour, "")
	hours := fs.Float64("hours", 0, "")
	asJSON := fs.Bool("json", false, "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return extraArgs("team", fs.Args()[1:])
	}
	window := *since
	if *hours > 0 {
		window = time.Duration(*hours * float64(time.Hour))
	}
	if window <= 0 {
		return usageError("team", "--since must be a positive duration, like 6h or 90m")
	}
	v, err := vaultFromFlag(*vaultFlag)
	if err != nil {
		return err
	}
	rep, err := team.Build(v.Root, v.Operator, v.Engagement, fs.Arg(0), window, time.Now())
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Print(team.Text(rep, time.Now(), roleLabel(vault.SavedRole(v.Root)) == "owner"))

	if fs.Arg(0) == "" {
		if r := recentBroadcasts(v.Root, v.Operator, time.Now()); r != "" {
			fmt.Print("\n" + r + "\n")
		}
	}
	return nil
}

func recentBroadcasts(root, me string, now time.Time) string {
	var recent []inbox.Item
	for _, it := range inbox.ReadAfter(root, 0) {
		if t := it.Time(); !t.IsZero() && now.Sub(t) <= hookRecent {
			recent = append(recent, it)
		}
	}
	return inbox.Render(recent, inbox.Self{Operator: me}, inbox.MaxRenderItems)
}
