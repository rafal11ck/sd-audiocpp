{ lib, buildGoModule }:
buildGoModule {
  pname = "sd-audiocpp";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      ./Makefile
      ./audiocpp.conf
      (lib.fileset.fileFilter (file: file.hasExt "go") ./.)
    ];
  };
  vendorHash = "sha256-A8ux2w6mrFgreFXWgUf7VzF/zJPspcwcR6Ucke3OwKg=";
  buildPhase = ''
    runHook preBuild
    make
    runHook postBuild
  '';
  checkPhase = ''
    runHook preCheck
    make check
    runHook postCheck
  '';
  installPhase = ''
    runHook preInstall
    make install PREFIX=$out SYSCONFDIR=$out/etc MODULEBINDIR=$out/libexec/speech-dispatcher-modules
    runHook postInstall
  '';
  meta = {
    description = "Speech Dispatcher output module that speaks through an audio.cpp server";
    platforms = lib.platforms.linux;
  };
}
