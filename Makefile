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
	for /d %%d in (dist\miaupaso-*-$(TARGET)) do copy /y "%%d\miaupaso.exe" "$(INSTALL_DIR)\"

clean:
	if exist "dist" rmdir /s /q "dist"
	if exist "miaupaso.exe" del /f /q "miaupaso.exe"
