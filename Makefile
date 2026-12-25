.PHONY: ui build test check-dist

ui:
	npm --prefix ui run build

build: ui
	go build -o knock .

test: ui
	go test ./...

check-dist: ui
	@test -z "$$(git status --porcelain -- ui/dist)" || \
		(echo "ui/dist differs from the built frontend; commit the rebuilt assets" >&2; exit 1)
