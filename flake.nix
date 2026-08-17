{
  description = "dokoker - docker compose wrapper with image reference tracking";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      forAllSystems = f: nixpkgs.lib.genAttrs [
        "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin"
      ] (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: rec {
        default = dokoker;
        dokoker = pkgs.buildGoModule {
          pname = "dokoker";
          version = "0.1.0";
          src = ./.;
          vendorHash = "sha256-uwBJAqN4sIepiiJf9lCDumLqfKJEowQO2tOiSWD3Fig=";
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" ];
          # The same file the binary embeds for `dokoker skill`, exposed so a
          # home-manager config can link it to ~/.claude/skills/dokoker/SKILL.md
          # without running the binary at build time.
          postInstall = ''
            install -Dm444 skill_template.md \
              $out/share/dokoker/skills/dokoker/SKILL.md
          '';
          meta = {
            description = "docker compose wrapper with image reference tracking";
            homepage = "https://github.com/yukitaka/dokoker";
            license = nixpkgs.lib.licenses.mit;
            mainProgram = "dokoker";
          };
        };
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls ];
        };
      });
    };
}
