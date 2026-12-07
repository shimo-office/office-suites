package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

func openPhase4PathParent(path string) (*os.Root, string, error) {
	dir, name := filepath.Split(filepath.Clean(path))
	if !filepath.IsLocal(name) || name == "." {
		return nil, "", errors.New("需要指定文件名")
	}
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	return root, name, err
}

func readPhase4LocalJSON(path string) ([]byte, error) {
	const maxJSONBytes = 2 << 20
	root, name, err := openPhase4PathParent(expandHome(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()

	info, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("JSON 输入需要是普通文件")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxJSONBytes {
		return nil, errors.New("JSON 输入超过 2 MiB")
	}
	return data, nil
}
