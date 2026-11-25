SHELL := cmd.exe
.SHELLFLAGS := /c
.DEFAULT_GOAL := build
.PHONY: build install clean

TARGET ?= windows_x64
INSTALL_DIR ?= C:\winapp\bin

build:
	go tool nsgo build -target $(TARGET) -installers=false

install: build
	if not exist "$(INSTALL_DIR)" mkdir "$(INSTALL_DIR)"
	for /d %%d in (dist\*-$(TARGET)) do copy /y "%%d\mytailcat.exe" "$(INSTALL_DIR)\"

clean:
	if exist "dist" rmdir /s /q "dist"
	if exist "mytailcat.exe" del /f /q "mytailcat.exe"
