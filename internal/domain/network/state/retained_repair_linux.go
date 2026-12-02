package state

import (
	"context"
	"errors"
)

// RepairRetainedSourceProducer removes the original Source exposure fence.
// The installed-service repair owner supplies its original, repeatable
// quiescence check. State holds both leases throughout the transaction.
func RepairRetainedSourceProducer(ctx context.Context, input Config, quiescent func() error) (result error) {
	cfg, err := repairConfiguration(ctx, input, quiescent, ErrSourceRepairUnavailable)
	if err != nil {
		return err
	}
	defer cfg.source.Close()
	cfg.sourceInfo.Serving = true
	repair, err := openSourceRepair(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, repair.close()) }()
	if err := quiescent(); err != nil {
		return err
	}
	if err := checkRepairInput(ctx, cfg); err != nil {
		return err
	}
	if err := quiescent(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := repair.checkHistory(); err != nil {
		return err
	}
	if err := checkRepairInput(ctx, cfg); err != nil {
		return err
	}
	return repair.roles.Remove(sourceProducer("server", cfg.root))
}

// RepairRetainedNodeDutyProducer removes the exact live node-duty fence.
// Descriptor's stage repair runs between the original quiescence checks,
// under the same retained State and participation leases.
func RepairRetainedNodeDutyProducer(ctx context.Context, input Config, name string, quiescent func() error, repairStage func([32]byte) error) (result error) {
	var role nodeDutyRepairRole
	switch name {
	case "forwarding":
		role = forwardingRepairRole
	case "join":
		role = joinRepairRole
	case "introduction":
		role = introductionRepairRole
	case "descriptor":
		role = descriptorRepairRole
	default:
		return errors.New("unknown node duty repair role")
	}
	if (name == "descriptor") != (repairStage != nil) {
		return role.unavailable
	}
	cfg, err := repairConfiguration(ctx, input, quiescent, role.unavailable)
	if err != nil {
		return err
	}
	defer cfg.source.Close()
	repair, err := openNodeDutyRepair(ctx, cfg, role)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, repair.close()) }()
	if err := quiescent(); err != nil {
		return err
	}
	if err := checkRepairInput(ctx, cfg); err != nil {
		return err
	}
	if repairStage != nil {
		current, err := repair.checkHistory()
		if err != nil {
			return err
		}
		if err := repairStage(current.Snapshot.NetworkID); err != nil {
			return err
		}
	}
	if err := quiescent(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := repair.checkHistory(); err != nil {
		return err
	}
	if err := checkRepairInput(ctx, cfg); err != nil {
		return err
	}
	return repair.roles.Remove(repair.producer)
}

func repairConfiguration(ctx context.Context, input Config, quiescent func() error, unavailable error) (config, error) {
	if ctx == nil || quiescent == nil {
		return config{}, unavailable
	}
	if err := ctx.Err(); err != nil {
		return config{}, errors.Join(unavailable, err)
	}
	resolved, err := validateConfig(input)
	if err != nil {
		return config{}, err
	}
	if resolved.sourceInfo.Configured || resolved.sourceInfo.Serving || resolved.automatic != 0 {
		resolved.source.Close()
		return config{}, unavailable
	}
	if err := checkRepairInput(ctx, resolved); err != nil {
		resolved.source.Close()
		return config{}, err
	}
	return resolved, nil
}

func checkRepairInput(ctx context.Context, cfg config) error {
	if cfg.permitWork != nil {
		if err := cfg.permitWork(); err != nil {
			return err
		}
	}
	return ctx.Err()
}
