{
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    tree-sitter-nix = {
      url = "github:nix-community/tree-sitter-nix";
      flake = false;
    };
  };

  outputs = { self, nixpkgs, tree-sitter-nix }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      packages = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};

          typenix = pkgs.buildGo126Module {
            pname = "typenix";
            version = "7.0.0-dev";

            src = self;

            vendorHash = "sha256-dBeHvSWuiCoAMezWx0VXstrATvmTILv183o2jWnc058=";

            # CGO is needed for tree-sitter-nix
            env.CGO_ENABLED = 1;

            subPackages = [ "cmd/tsgo" ];

            ldflags = [ "-s" "-w" ];

            # Point upstream symlink at tree-sitter-nix source
            preBuild = ''
              ln -sfn ${tree-sitter-nix}/src internal/nixparser/treesitter_nix/upstream
            '';

            postInstall = ''
              mv $out/bin/tsgo $out/bin/typenix
              mkdir -p $out/share/nixlibs
              cp internal/bundled/nixlibs/*.d.ts $out/share/nixlibs/
            '';

            meta = {
              description = "TypeScript compiler in Go with native Nix support";
              mainProgram = "typenix";
            };
          };

          # Patch extension source: remove @vscode/vsce devDep (pulls in native keytar)
          extensionSrc = pkgs.runCommand "typenix-extension-src" {
            src = "${self}/_extension";
            nativeBuildInputs = [ pkgs.python3 ];
          } ''
            cp -r $src $out
            chmod -R u+w $out
            python3 -c "
            import json, sys
            with open('$out/package.json') as f:
                d = json.load(f)
            d['devDependencies'] = {k:v for k,v in d.get('devDependencies',{}).items() if 'vsce' not in k}
            with open('$out/package.json', 'w') as f:
                json.dump(d, f, indent=4)
                f.write('\n')
            "
          '';

          vscode-extension = pkgs.buildNpmPackage {
            pname = "typenix-vscode";
            version = "7.0.0-dev";

            src = extensionSrc;

            npmDepsHash = "sha256-s4D+JxR6GCyL+LunCG5IZOncfOlahW1VfC/zKafhYQk=";

            nativeBuildInputs = [ pkgs.vsce ];

            dontNpmBuild = true;

            buildPhase = ''
              runHook preBuild

              # Bundle extension JS
              npx esbuild src/extension.ts \
                --bundle \
                --external:vscode \
                --platform=node \
                --format=cjs \
                --outfile=dist/extension.bundle.js \
                --minify

              # Place binary and nixlibs
              mkdir -p lib/nixlibs
              cp ${typenix}/bin/typenix lib/typenix
              cp ${typenix}/share/nixlibs/*.d.ts lib/nixlibs/

              # Package VSIX
              vsce package --no-dependencies --allow-package-secrets slack -o typenix.vsix

              runHook postBuild
            '';

            installPhase = ''
              runHook preInstall
              mkdir -p $out
              cp typenix.vsix $out/typenix.vsix
              runHook postInstall
            '';

            meta = {
              description = "TypeNix VS Code extension - TypeScript IDE support for Nix";
            };
          };

        in {
          inherit typenix vscode-extension;
          default = typenix;
        });

      devShells = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            buildInputs = [
              pkgs.go_1_26
              pkgs.nodejs
            ];
            shellHook = ''
              ln -sfn ${tree-sitter-nix}/src internal/nixparser/treesitter_nix/upstream
              alias typenix="${pkgs.go_1_26}/bin/go run ./cmd/tsgo/"
            '';
          };
        });
    };
}
