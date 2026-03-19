SHELL := /bin/zsh

.PHONY: test test-go test-python run-platform run-fakefacilitator run-demo-upstream run-reconcile run-resultgc demo-setup

test: test-go test-python

test-go:
	go test ./...

test-python:
	PYTHONDONTWRITEBYTECODE=1 python -c "import buyer.__main__, buyer.approval, buyer.signer, buyer.skill"
	PYTHONDONTWRITEBYTECODE=1 python -c "import runpy; runpy.run_path('scripts/demo_setup.py', run_name='demo_setup_import_check')"
	python -m unittest discover -s buyer/tests -p 'test_*.py'

run-platform:
	DEV_ALLOW_PRIVATE_UPSTREAMS=true \
	X402_FACILITATOR_URL=http://localhost:8081 \
	go run ./cmd/platformd

run-fakefacilitator:
	go run ./cmd/fakefacilitator

run-demo-upstream:
	go run ./cmd/demo-upstream

run-reconcile:
	go run ./cmd/reconcile

run-resultgc:
	go run ./cmd/resultgc

demo-setup:
	python scripts/demo_setup.py
