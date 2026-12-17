package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"
)

var ErrInstanceNotFound = errors.New("インスタンスが見つかりません")

func readInstanceMode(settingRepo *repository.SettingRepo) (string, error) {
	setting, err := settingRepo.Get(model.InstanceModeSettingKey)
	if err != nil {
		return "", err
	}
	if setting == nil || len(setting.Value) == 0 {
		return model.InstanceModeAllowlist, nil
	}
	var mode string
	if err := json.Unmarshal(setting.Value, &mode); err != nil {
		return "", err
	}
	if !model.IsValidInstanceMode(mode) {
		return "", fmt.Errorf("不正なインスタンスモードです")
	}
	return mode, nil
}

func validateInstanceDescription(description string) (*string, error) {
	trimmed := strings.TrimSpace(description)
	if utf8.RuneCountInString(trimmed) > 255 {
		return nil, &ValidationError{Message: "説明は255文字以内で指定してください"}
	}
	return &trimmed, nil
}

func updatedInstanceDescription(description *string) (*string, error) {
	if description == nil {
		return nil, nil
	}
	return validateInstanceDescription(*description)
}

func instanceDuplicateError(err error, message string) error {
	if errors.Is(err, repository.ErrInstanceAlreadyExists) {
		return &ValidationError{Message: message}
	}
	return err
}
