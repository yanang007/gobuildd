//go:build !linux && !darwin && !windows

package daemon

import (
	"errors"

	"github.com/kardianos/service"
)

var unsupported = errors.New("unsupported service platform")

func Run(string) error                            { return unsupported }
func platform(*service.Config, bool) error        { return unsupported }
func prepare(*service.Config, string, bool) error { return unsupported }
