package launch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source/serving"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	nodeplan "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"github.com/dianabuilds/ardents-network/internal/host/process"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// repair observes the original public declaration and manager for one retained
// duty. Only State can clear an admitted original producer fence.
func repair(ctx context.Context, role, path string) (result error) {
	if ctx == nil || ctx.Err() != nil {
		return artifacts.ErrObservedInput
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	inputs := artifacts.NewObservedInputs(bounded, nil)
	defer func() { result = errors.Join(result, inputs.Close()) }()
	file, err := inputs.Acquire(path, 16<<10, false)
	if err != nil {
		return err
	}
	info := file.Info()
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || native.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return artifacts.ErrObservedInput
	}
	var network *state.AuthorityDeclaration
	var roots []string
	if role == "source" {
		plan, err := servingdeclaration.DecodeServingDeclaration(file.Bytes())
		if err != nil || !serving.ValidDeclaration(plan) {
			return artifacts.ErrObservedInput
		}
		network = (*state.AuthorityDeclaration)(plan.Network)
		roots = []string{network.Root, plan.ParticipationRoot}
	} else {
		plan, declaredRoots, err := nodeplan.RepairDeclaration(role, file.Bytes())
		pins := (*state.AuthorityDeclaration)(&plan)
		if err != nil || !pins.ValidShape() {
			return artifacts.ErrObservedInput
		}
		network, roots = pins, declaredRoots
	}
	if err := inputs.Check(); err != nil {
		return err
	}
	config, err := network.Config()
	if err != nil {
		return err
	}
	config.LocalRoleStateRoot = roots[1]
	config.PermitWork = inputs.Check
	if err := process.RequireUnprivilegedPrincipal(); err != nil {
		return err
	}
	principal, err := user.Lookup(systemd.InfrastructureAccount(role))
	if err != nil || principal.Uid != strconv.Itoa(os.Geteuid()) || principal.Gid != strconv.Itoa(os.Getegid()) {
		return artifacts.ErrObservedInput
	}
	manager, err := systemd.OpenServiceReference(bounded, role)
	if manager != nil {
		defer func() { result = errors.Join(result, manager.Close()) }()
	}
	if err != nil {
		return err
	}
	if role == "source" {
		return repairRetainedSourceProducer(bounded, config, manager, path)
	}
	return repairNodeProducer(bounded, role, config, manager, path, roots)
}

// RunRepair adapts retained recovery to the command writers and exit status.
func RunRepair(ctx context.Context, role string, args []string, out, diagnostic io.Writer) int {
	if ctx == nil || ctx.Err() != nil || len(args) != 1 {
		return 2
	}
	if err := repair(ctx, role, args[0]); err != nil {
		if writeRepairFailure(diagnostic, role, err) != nil {
			return 2
		}
		return 1
	}
	if _, err := io.WriteString(out, "repaired\n"); err != nil {
		return 2
	}
	return 0
}

func writeRepairFailure(out io.Writer, role string, cause error) error {
	if role == "source" {
		return serving.WriteFailureReport(out, "repair", &serving.Terminal{FirstOwner: "state", First: cause})
	}
	node := nodeRepairRole(role)
	if node.name == "" {
		return node.unavailable
	}
	raw, err := json.Marshal(struct {
		Operation  string `json:"operation"`
		Phase      string `json:"phase"`
		Outcome    string `json:"outcome"`
		FirstOwner string `json:"first_owner"`
	}{"node." + node.name, "repair", "failed", "state"})
	if err != nil {
		return err
	}
	return commandoutput.WriteReport(context.Background(), out, append(raw, '\n'))
}
