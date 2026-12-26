{
  pkgs,
  lib,
  config,
  ...
}:

{
  packages = [
    pkgs.golangci-lint
  ];

  languages.go.enable = true;

  languages.javascript = {
    enable = true;
    package = pkgs.nodejs_26;
    directory = "web";
    npm = {
      enable = true;
      install.enable = true;
    };
  };

  services.postgres = {
    enable = true;
    package = pkgs.postgresql_19;
    initialDatabases = [ { name = "leavarr"; } ];
  };

  env.DATABASE_URL = "postgres:///leavarr";
  env.GOTOOLCHAIN = lib.mkForce "auto";

  processes = lib.optionalAttrs (!config.devenv.isTesting) {
    server.exec = ''
      [ -e leavarr.yaml ] || echo 'database: { url: { env: DATABASE_URL } }' > leavarr.yaml
      npm --prefix web run build
      LEAVARR_CONFIG=leavarr.yaml LEAVARR_LISTEN_ADDR=127.0.0.1:8080 exec go run ./cmd/leavarr
    '';
    web.exec = "npm --prefix web run dev";
  };

  tasks = {
    "test:format".exec = "npm --prefix web run format:check";
    "test:types".exec = "npm --prefix web run check";
    "test:build".exec = "npm --prefix web run build";
    "test:go" = {
      exec = "LEAVARR_TEST_DATABASE_URL=$DATABASE_URL go test ./...";
      after = [ "test:build" ];
    };
    "test:lint" = {
      exec = "golangci-lint run";
      after = [ "test:build" ];
    };
  };

  enterTest = ''
    devenv tasks run test:format test:types test:build test:go test:lint
  '';
}
