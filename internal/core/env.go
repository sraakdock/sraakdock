package core

import (
	"slices"

	"github.com/sraakdock/sraakdock/internal/model"
)

// sealEnv prepares submitted variables for storage. An empty value for a saved
// secret keeps it; it is never turned back into a plain variable that way.
func (c *Core) sealEnv(old, next []model.KeyValue) ([]model.KeyValue, error) {
	out := []model.KeyValue{}
	for _, e := range next {
		i := slices.IndexFunc(old, func(o model.KeyValue) bool { return o.Secret && o.Key == e.Key })
		switch {
		case e.Value == "" && i >= 0 && e.Secret:
			e.Value = old[i].Value
		case e.Value == "" && (i >= 0 || e.Secret):
			return nil, Invalid("enter a value for %s", e.Key)
		case e.Secret:
			e.Value = c.Box.Seal(e.Value)
		}
		e.Unset = false
		out = append(out, e)
	}
	return out, nil
}

// envList returns the app's variables as KEY=value with secrets decrypted.
func (c *Core) envList(a *model.App) ([]string, error) {
	var out []string
	for _, e := range a.EnvVars {
		v := e.Value
		if e.Secret {
			var err error
			if v, err = c.Box.Open(v); err != nil {
				return nil, err
			}
		}
		out = append(out, e.Key+"="+v)
	}
	return out, nil
}
