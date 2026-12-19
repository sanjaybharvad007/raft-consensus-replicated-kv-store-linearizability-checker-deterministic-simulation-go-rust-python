# `make build` compiles the simulator and the server (Go), the checker (Rust) and the Java client into build/.
.PHONY: build go rust java test experiments report clean

build: go rust java

go:
	mkdir -p build
	cd go && go build -o ../build/raftsim ./cmd/raftsim && go build -o ../build/kvnode ./cmd/kvnode

rust:
	mkdir -p build
	cd checker && cargo build --release
	cp checker/target/release/lincheck build/

java:
	mkdir -p build/java
	javac -d build/java sdk/java/src/raftclient/*.java

test: build
	cd go && go vet ./... && go test ./...
	cd checker && cargo test --release
	cd sdk/typescript && node --test test/*.test.ts
	java -cp build/java raftclient.ClientTest
	python -m pytest -q

experiments: build
	python experiments/run_all.py

report:
	python scripts/report.py

clean:
	rm -rf build artifacts checker/target
