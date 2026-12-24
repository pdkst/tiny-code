package slash

import "testing"

func TestModelsCommandMatch(t *testing.T) {
	cmd := &ModelsCommand{}
	if !cmd.Match("/models") {
		t.Error("/models should match")
	}
	if !cmd.Match("/models save") {
		t.Error("/models save should match")
	}
	if cmd.Match("/model") {
		t.Error("/model must not match /models")
	}
	if cmd.Match("/modelsx") {
		t.Error("/modelsx must not match")
	}
}

func TestModelsCommandHandle(t *testing.T) {
	cmd := &ModelsCommand{}
	if res := cmd.Handle("/models"); res.Action != ActionShowEndpointModels {
		t.Errorf("plain /models should open the picker, got action %v", res.Action)
	}
	if res := cmd.Handle("/models save"); res.Action != ActionSaveEndpointModels {
		t.Errorf("/models save should merge, got action %v", res.Action)
	}
	if res := cmd.Handle("/models  "); res.Action != ActionShowEndpointModels {
		t.Errorf("whitespace-only arg should open the picker, got action %v", res.Action)
	}
}

func TestModelsCommandRegistered(t *testing.T) {
	reg := NewRegistry()
	if _, ok := reg.commands["/models"]; !ok {
		t.Error("/models should be registered in the default registry")
	}
}
