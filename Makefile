SHELL := cmd.exe
.SHELLFLAGS := /c

.PHONY: build clean

build:
	go tool nsgo build -target windows_x64 -installers=false

clean:
	if exist "dist" rmdir /s /q "dist"
