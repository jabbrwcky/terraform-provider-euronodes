package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

// vm is a row of MyVMs.
type vm struct {
	VMID          int64  `json:"vmid"`
	ProvisionedID string `json:"provisioned_id"`
	Name          string `json:"name"`
	Model         string `json:"model"`
	Region        string `json:"region"`
	IP            string `json:"ip"`
	IP6           string `json:"ip6"`
	MAC           string `json:"mac"`
	Project       string `json:"project"`
	PowerStatus   string `json:"power_status"`
	IsLocked      bool   `json:"is_locked"`
	VLAN          *struct {
		Tag int64 `json:"tag"`
	} `json:"vlan"`
}

func findVM(ctx context.Context, c *client.Client, column string, value any) ([]vm, error) {
	var vms []vm
	err := c.Get(ctx, "MyVMs", url.Values{column: {client.Eq(value)}}, &vms)
	return vms, err
}

func vmByID(ctx context.Context, c *client.Client, id int64) (*vm, error) {
	return getOne[vm](ctx, c, "MyVMs", "vmid", id)
}

func findTemplate(ctx context.Context, c *client.Client, name string) (apiTemplate, error) {
	var found []apiTemplate
	if err := c.Get(ctx, "NewOrderGetSystems", url.Values{"tpl_name": {client.Eq(name)}}, &found); err != nil {
		return apiTemplate{}, err
	}
	switch len(found) {
	case 0:
		return apiTemplate{}, fmt.Errorf("no template named %q, see the euronodes_os_templates data source", name)
	case 1:
		return found[0], nil
	}
	return apiTemplate{}, fmt.Errorf("%d templates are named %q", len(found), name)
}

// errMaybeOrdered marks a failed VmCreate that may have bought the VM anyway.
var errMaybeOrdered = errors.New("the VM may or may not be ordered. Look in the Euronodes panel, and import the VM if it exists")

// orderVM calls VmCreate. It retries only while the API reports another order in progress,
// and runs check before each attempt, because that other order can be the same VM.
func orderVM(ctx context.Context, c *client.Client, args map[string]any, check func(context.Context) error) (string, error) {
	var out struct {
		Password string `json:"root_password"`
	}
	err := c.Poll(ctx, func(ctx context.Context) (bool, error) {
		if err := check(ctx); err != nil {
			return false, err
		}
		err := c.RPC(ctx, "VmCreate", args, &out)
		var apiErr *client.APIError
		switch {
		case err == nil:
			return true, nil
		case errors.As(err, &apiErr) && strings.Contains(apiErr.Message, "VM creation already in progress"):
			return false, nil
		case errors.As(err, &apiErr) && apiErr.Status < 500:
			return false, err
		}
		return false, fmt.Errorf("%w: %w", errMaybeOrdered, err)
	})
	return out.Password, err
}

// changeVM sends an RPC and waits until the VM shows the change.
func changeVM(ctx context.Context, c *client.Client, rpc string, args map[string]any, id int64, done func(vm) bool) error {
	if err := c.RPC(ctx, rpc, args, nil); err != nil {
		return err
	}
	err := waitFor(ctx, c, func(ctx context.Context) (bool, error) {
		v, err := vmByID(ctx, c, id)
		return v != nil && done(*v), err
	})
	if err != nil {
		return fmt.Errorf("%s was accepted, but MyVMs does not show the change: %w", rpc, err)
	}
	return nil
}

func setProtected(ctx context.Context, c *client.Client, id int64, on bool) error {
	state := 0
	if on {
		state = 1
	}
	return changeVM(ctx, c, "VmProtectionsSet", map[string]any{"p_vmids": []int64{id}, "p_state": state}, id,
		func(v vm) bool { return v.IsLocked == on })
}

func attachVLAN(ctx context.Context, c *client.Client, id, tag int64) error {
	return changeVM(ctx, c, "VmVlanVmsAdd", map[string]any{"p_vmids": []int64{id}, "p_tag": tag}, id,
		func(v vm) bool { return v.VLAN != nil && v.VLAN.Tag == tag })
}
