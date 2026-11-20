package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSPDX(t *testing.T) {
	for text, want := range map[string]string{
		"Apache License\n Version 2.0, January 2004":                                         "Apache-2.0",
		"Permission is hereby granted, free of charge, to any person":                        "MIT",
		"Redistribution and use in source and binary forms ... Neither the name of":          "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without modification":    "BSD-2-Clause",
		"MIT part: Permission is hereby granted, free of charge. Apache License Version 2.0": "Apache-2.0 AND MIT",
	} {
		if got, err := spdx(text); err != nil || got != want {
			t.Errorf("spdx(%q) = %q, %v; want %q", text, got, err, want)
		}
	}
	if _, err := spdx("all rights reserved"); err == nil {
		t.Error("an unknown license must be an error, not silently shipped")
	}
}

func fakeModule(t *testing.T, path string, files map[string]string) module {
	dir := t.TempDir()
	for n, c := range files {
		os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644)
	}
	return module{Path: path, Version: "v1.0.0", Dir: dir}
}

func TestBuild(t *testing.T) {
	apache := "Apache License\nVersion 2.0"
	mods := []module{
		fakeModule(t, "github.com/aws/aws-sdk-go-v2", map[string]string{"LICENSE.txt": apache, "NOTICE.txt": "AWS SDK for Go"}),
		fakeModule(t, "github.com/aws/aws-sdk-go-v2/service/ssm", map[string]string{"LICENSE.txt": apache}),
		fakeModule(t, "example.com/mit", map[string]string{"LICENSE": "Permission is hereby granted, free of charge"}),
	}
	text, comps, err := build(mods)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, apache) != 1 || !strings.Contains(text, "License: same text as github.com/aws/aws-sdk-go-v2") {
		t.Errorf("identical license texts must be printed once:\n%s", text)
	}
	if len(comps) != 2 || comps[0].Name != "AWS SDK for Go v2" || len(comps[0].Modules) != 2 || comps[0].Notice != "AWS SDK for Go" ||
		comps[1].License != "MIT" {
		t.Errorf("components: %+v", comps)
	}
	if _, _, err := build([]module{fakeModule(t, "example.com/none", map[string]string{"README": "x"})}); err == nil {
		t.Error("a module without a license file must fail")
	}
}
