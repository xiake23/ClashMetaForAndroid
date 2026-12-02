package config

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/metacubex/mihomo/common/yaml"
	"github.com/metacubex/mihomo/config"
)

func WriteEffectiveYaml(path string, extensions Extensions, output string) error {
	if output == "" {
		return errors.New("missing YAML output path")
	}
	_, cfg, err := prepareConfig(path, extensions, output)
	if err != nil {
		return err
	}
	destroyProviders(cfg)
	return nil
}

func prepareConfig(path string, extensions Extensions, output string) (*config.RawConfig, *config.Config, error) {
	raw, err := UnmarshalAndPatch(path, extensions)
	if err != nil {
		return nil, nil, err
	}

	// Parse sorts proxy groups in place. Capture its exact input while the
	// original group declaration order is still available.
	var snapshot []byte
	if output != "" {
		snapshot, err = yaml.Marshal(raw)
		if err != nil {
			return nil, nil, err
		}
	}
	cfg, err := Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	if output != "" {
		if err := writePrivateYaml(output, snapshot); err != nil {
			destroyProviders(cfg)
			return nil, nil, err
		}
	}
	return raw, cfg, nil
}

func writePrivateYaml(output string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(output), ".effective-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), output)
}
