.PHONY: build web run dev-server dev-web clean

# Single self-contained binary: build the frontend, then embed it into the Go binary.
build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o lm-ground .

web:
	cd web && pnpm install --frozen-lockfile && pnpm build

run: build
	./lm-ground

# Development: run these two in separate terminals, then open http://localhost:5173
dev-server:
	mkdir -p web/dist && touch web/dist/.keep
	go run . serve --addr 127.0.0.1:8600
dev-web:
	cd web && pnpm dev

clean:
	rm -rf lm-ground web/dist
