/** Core Nix/nixpkgs type definitions */

interface DerivationAttrs {
  pname: string;
  version: string;
  name?: string;
  src?: Source;
  nativeBuildInputs?: Derivation[];
  buildInputs?: Derivation[];
  propagatedBuildInputs?: Derivation[];
  propagatedNativeBuildInputs?: Derivation[];
  nativeCheckInputs?: Derivation[];
  nativeInstallCheckInputs?: Derivation[];
  checkInputs?: Derivation[];
  patches?: any[];
  outputs?: string[];
  unpackPhase?: string | null;
  patchPhase?: string | null;
  configurePhase?: string | null;
  buildPhase?: string | null;
  checkPhase?: string | null;
  installPhase?: string | null;
  fixupPhase?: string | null;
  preBuild?: string;
  postBuild?: string;
  preConfigure?: string;
  postConfigure?: string;
  preInstall?: string;
  postInstall?: string;
  preFixup?: string;
  postFixup?: string;
  preCheck?: string;
  postCheck?: string;
  configureFlags?: string[];
  cmakeFlags?: string[];
  mesonFlags?: string[];
  makeFlags?: string[];
  enableParallelBuilding?: boolean;
  doCheck?: boolean;
  doInstallCheck?: boolean;
  dontBuild?: boolean;
  dontConfigure?: boolean;
  dontInstall?: boolean;
  strictDeps?: boolean;
  meta?: Meta;
  passthru?: Record<string, unknown>;
  env?: Record<string, string>;
  [key: string]: any;
}

interface Derivation {
  pname: string;
  version: string;
  name: string;
  outPath: string;
  out: Derivation;
  dev?: Derivation;
  lib?: Derivation;
  override: (args: Record<string, unknown>) => Derivation;
  overrideAttrs: (f: (old: DerivationAttrs) => Partial<DerivationAttrs>) => Derivation;
  meta?: Meta;
  [key: string]: unknown;
}

interface Source extends Derivation {
  url?: string;
  urls?: string[];
  hash?: string;
}

interface Meta {
  description?: string;
  homepage?: string;
  license?: License | License[];
  maintainers?: Maintainer[];
  platforms?: Platform[];
  broken?: boolean;
  mainProgram?: string;
  changelog?: string;
  longDescription?: string;
  [key: string]: unknown;
}

interface License {
  spdxId?: string;
  fullName: string;
  free?: boolean;
  shortName: string;
}

interface Maintainer {
  name?: string;
  email?: string;
  github?: string;
  githubId?: number;
}

type Platform = string;

interface Stdenv {
  mkDerivation(attrs: DerivationAttrs): Derivation;
  mkDerivation(f: (finalAttrs: any) => any): Derivation;
  hostPlatform: PlatformInfo;
  buildPlatform: PlatformInfo;
  cc: { targetPrefix: string; [key: string]: unknown };
  isDarwin: boolean;
  isLinux: boolean;
  shell: string;
  system: string;
  [key: string]: unknown;
}

interface PlatformInfo {
  isDarwin: boolean;
  isLinux: boolean;
  isFreeBSD: boolean;
  isWindows: boolean;
  isStatic: boolean;
  isAarch64: boolean;
  isx86_64: boolean;
  system: string;
  config: string;
  [key: string]: unknown;
}

interface Lib {
  licenses: Record<string, License>;
  platforms: { all: Platform[]; linux: Platform[]; darwin: Platform[]; [key: string]: Platform[] };
  maintainers: Record<string, Maintainer>;
  meta: { availableOn: (platform: PlatformInfo) => (pkg: Derivation) => boolean; [key: string]: unknown };
  optional: <T>(cond: unknown) => (val: T) => T[];
  optionals: <T>(cond: unknown) => (vals: T[]) => T[];
  optionalString: (cond: unknown) => (str: string) => string;
  [key: string]: unknown;
}

interface FetchUrlArgs {
  url?: string;
  urls?: string[];
  hash?: string;
  sha256?: string;
  name?: string;
  [key: string]: unknown;
}

interface FetchFromGitHubArgs {
  owner: string;
  repo: string;
  rev?: string;
  tag?: string;
  hash?: string;
  sha256?: string;
  fetchSubmodules?: boolean;
  [key: string]: unknown;
}

declare function fetchurl(args: FetchUrlArgs): Source;
declare function fetchFromGitHub(args: FetchFromGitHubArgs): Source;
declare function placeholder(name: string): string;

// callPackage: the core nixpkgs composition function.
// Takes a package function (or path to one) and optional overrides.
// Returns whatever the package function returns (usually Derivation).
// Nixpkgs: the top-level package set. Every attr is either a Derivation,
// a builder function, a lib subset, or another nested package set.
interface Nixpkgs {
  lib: Lib;
  stdenv: Stdenv;
  stdenvNoCC: Stdenv;
  callPackage: (fn: any, overrides?: Record<string, any>) => Derivation;
  fetchurl: typeof fetchurl;
  fetchFromGitHub: typeof fetchFromGitHub;
  fetchpatch: (args: FetchUrlArgs) => Source;
  fetchpatch2: (args: FetchUrlArgs) => Source;
  buildGoModule: typeof buildGoModule;
  buildNpmPackage: typeof buildNpmPackage;
  buildPythonPackage: typeof buildPythonPackage;
  buildPythonApplication: typeof buildPythonApplication;
  rustPlatform: { buildRustPackage: (attrs: DerivationAttrs & { cargoHash?: string | null; [key: string]: any }) => Derivation; [key: string]: any };
  python3: Derivation & { pkgs: Record<string, any>; withPackages: (ps: (pkgs: any) => any[]) => Derivation };
  python3Packages: Record<string, any>;
  pkg_config: Derivation;
  cmake: Derivation;
  ninja: Derivation;
  meson: Derivation;
  makeWrapper: Derivation;
  installShellFiles: Derivation;
  autoreconfHook: Derivation;
  versionCheckHook: Derivation;
  nixosTests: Record<string, any>;
  testers: Record<string, any>;
  nix_update_script: (args?: Record<string, any>) => Derivation;
  [key: string]: any;
}

declare function callPackage(fn: any, overrides?: Record<string, any>): Derivation;
declare function callPackages(fn: any, overrides?: Record<string, any>): Record<string, Derivation>;

// Common builders — all return Derivation
declare function buildGoModule(attrs: DerivationAttrs & { vendorHash?: string | null; [key: string]: any }): Derivation;
declare function buildNpmPackage(attrs: DerivationAttrs & { npmDepsHash?: string; [key: string]: any }): Derivation;
declare function buildPythonPackage(attrs: DerivationAttrs & { [key: string]: any }): Derivation;
declare function buildPythonApplication(attrs: DerivationAttrs & { [key: string]: any }): Derivation;

// Nixpkgs utilities
declare function makeOverridable<T>(f: (...args: any[]) => T, args: any): T & { override: (newArgs: any) => T };
declare function lowPrio(drv: Derivation): Derivation;
declare function hiPrio(drv: Derivation): Derivation;
declare function recurseIntoAttrs<T>(attrs: T): T;
declare function dontRecurseIntoAttrs<T>(attrs: T): T;
