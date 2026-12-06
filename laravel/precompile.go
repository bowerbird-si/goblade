package laravel

import (
	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/bladetransform"
)

func lowerDirectives(source goblade.Source) (string, error) {
	edits, err := bladetransform.Laravel(source.Text)
	if err != nil {
		return "", err
	}
	return bladetransform.Apply(source.Text, edits), nil
}
