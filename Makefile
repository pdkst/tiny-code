.PHONY: build clean

APP_NAME = litecode
DIST_DIR = dist

build:
	@mkdir -p $(DIST_DIR)
	go build -o $(DIST_DIR)/$(APP_NAME) ./cmd/litecode

clean:
	@rm -rf $(DIST_DIR)
