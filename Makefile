.PHONY: help build test lint clean run

BINARY_NAME := gitlab-rebaseur
BIN_DIR     := bin

## help: affiche les cibles disponibles (défaut)
help:
	@grep -E '^##' Makefile | sed 's/## //'

## build: compile le binaire dans bin/
build:
	go build -o $(BIN_DIR)/$(BINARY_NAME) .

## test: lance tous les tests
test:
	go test ./...

## lint: vérifie le code avec go vet
lint:
	go vet ./...

## clean: supprime les artefacts de build
clean:
	rm -rf $(BIN_DIR)

## install: installe le rebaseur sur la machine
install:
	go install

## run: exécute l'outil (usage: make run GITLAB_URL=... PROJECT=... AUTHOR=...)
run:
	GITLAB_TOKEN=$(GITLAB_TOKEN) go run . \
		--gitlab-url "$(GITLAB_URL)" \
		--project "$(PROJECT)" \
		--author "$(AUTHOR)"
