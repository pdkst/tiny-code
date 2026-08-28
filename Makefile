.PHONY: build clean

APP_NAME = tiny-code
DIST_DIR = dist

build:
	@mkdir -p $(DIST_DIR)
	go build -o $(DIST_DIR)/$(APP_NAME) ./cmd/tiny-code

clean:
	@rm -rf $(DIST_DIR)
