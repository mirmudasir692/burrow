	package services

	import (
		"fmt"
		"log/slog"

		"github.com/mirmudasir692/burrow/src/utils"
	)

	type Service struct {
		BaseHost   string
		PublicPort int
		Log        *slog.Logger
	}

	func (s *Service) ForwardPort(localPort int) (string, error) {
		url, err := utils.GenerateURL()
		fmt.Println("Generated URL:", url)
		utils.BindPortWithUrl(localPort, url)
		if err != nil {
			s.Log.Error("failed to forward port", "error", err)
			return "", err
		}
		return url, nil
	}
	func (s *Service) StopPortForwarding() (int, error) {
		utils.UnbindPortWithUrl()
		return 0, nil
	}
