{ stdenv, fetchurl }:

stdenv.mkDerivation {
  pname = "hello";
  version = "1.0";

  src = fetchurl {
    url = "https://example.com/hello-1.0.tar.gz";
    hash = "sha256-abc123";
  };

  meta = {
    description = "A test package";
  };
}
