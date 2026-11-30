package main

import (
	"flag"
	"testing"
)

// AC (KIN-123): the attachment quota defaults to 2 GiB and is set by flag or environment; 0 turns uploads off.
func TestAttachmentQuotaFlag(t *testing.T) {
	t.Parallel()
	parse := func(env map[string]string, args ...string) (int64, error) {
		fset := flag.NewFlagSet("t", flag.ContinueOnError)
		f := addAttachmentFlags(fset, func(k string) string { return env[k] })
		if err := fset.Parse(args); err != nil {
			return 0, err
		}
		l, err := f.limits()
		return l.Quota, err
	}
	for _, c := range []struct {
		env  map[string]string
		args []string
		want int64
	}{
		{nil, nil, 2 << 30},
		{nil, []string{"--attachments-quota-mb", "512"}, 512 << 20},
		{nil, []string{"--attachments-quota-mb", "0"}, 0},
		{map[string]string{"KINDEV_ATTACHMENTS_QUOTA_MB": "100"}, nil, 100 << 20},
	} {
		if q, err := parse(c.env, c.args...); err != nil || q != c.want {
			t.Errorf("%v %v: %d %v", c.env, c.args, q, err)
		}
	}
	for _, c := range []struct {
		env  map[string]string
		args []string
	}{
		{nil, []string{"--attachments-quota-mb", "-1"}},
		{nil, []string{"--attachments-quota-mb", "99999999999"}},
		{map[string]string{"KINDEV_ATTACHMENTS_QUOTA_MB": "lots"}, nil},
	} {
		if _, err := parse(c.env, c.args...); err == nil {
			t.Errorf("%v %v accepted", c.env, c.args)
		}
	}
}
