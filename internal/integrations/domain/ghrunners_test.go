package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func TestValidateRunnerLabels(t *testing.T) {
	t.Parallel()
	many := make([]string, domain.MaxRunnerLabels+1)
	for i := range many {
		many[i] = "l"
	}
	for name, tc := range map[string]struct {
		labels []string
		ok     bool
	}{
		"pool and gpu":  {[]string{"kindev-pool", "gpu"}, true},
		"empty set":     {nil, false},
		"too many":      {many, false},
		"empty label":   {[]string{""}, false},
		"slash":         {[]string{"a/b"}, false},
		"comma":         {[]string{"a,b"}, false},
		"dot":           {[]string{"."}, false},
		"dot dot":       {[]string{".."}, false},
		"space":         {[]string{"a b"}, false},
		"control":       {[]string{"a\x00"}, false},
		"too long":      {[]string{strings.Repeat("x", 101)}, false},
		"unicode label": {[]string{"сборка"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := domain.ValidateRunnerLabels(tc.labels)
			var ve *domain.ValidationError
			if tc.ok != (err == nil) || (err != nil && !errors.As(err, &ve)) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestActionsRunnerCustomLabels(t *testing.T) {
	t.Parallel()
	r := domain.ActionsRunner{Labels: []domain.RunnerLabel{{Name: "self-hosted", ReadOnly: true}, {Name: "kindev-pool"}, {Name: "Linux", ReadOnly: true}}}
	if got := r.CustomLabels(); !reflect.DeepEqual(got, []string{"kindev-pool"}) {
		t.Fatalf("custom = %v", got)
	}
}
