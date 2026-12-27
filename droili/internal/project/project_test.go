package project

import "testing"

func TestValidateProjectName(t *testing.T) {
	for _, name := range []string{"hello", "MyApp2", "app_name"} {
		if err := ValidateProjectName(name); err != nil {
			t.Errorf("expected %q to be valid: %v", name, err)
		}
	}
	for _, name := range []string{"", "../bad", "2app", "hello world"} {
		if err := ValidateProjectName(name); err == nil {
			t.Errorf("expected %q to be invalid", name)
		}
	}
}

func TestValidatePackageName(t *testing.T) {
	if err := ValidatePackageName("dev.example.myapp"); err != nil {
		t.Fatalf("expected package to be valid: %v", err)
	}
	for _, name := range []string{"example", "Dev.example", "dev..app", "dev.example-app"} {
		if err := ValidatePackageName(name); err == nil {
			t.Errorf("expected %q to be invalid", name)
		}
	}
}
