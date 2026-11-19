SHELL := cmd.exe
.SHELLFLAGS := /c

.PHONY: build clean

build:
	go tool mygo build -platform windows/amd64 -skip-installer

clean:
	if exist "build" rmdir /s /q "build"
