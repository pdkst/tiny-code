.PHONY: build clean

APP_NAME = tc
DIST_DIR = dist

build:
	@mkdir -p $(DIST_DIR)
	go build -o $(DIST_DIR)/$(APP_NAME) ./cmd/tc

clean:
	@rm -rf $(DIST_DIR)
