package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"epsgen/internal/hostupdate"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "keygen":
		keygen()
	case "sign":
		sign(os.Args[2:])
	case "verify":
		verify(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}

func keygen() {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("EPSGEN_RELEASE_PUBLIC_KEY=%s\n", hex.EncodeToString(publicKey))
	fmt.Printf("EPSGEN_RELEASE_SIGNING_KEY=%s\n", hex.EncodeToString(privateKey))
}

func sign(args []string) {
	flags := flag.NewFlagSet("sign", flag.ExitOnError)
	packagePath := flags.String("package", "", "path to the Debian package")
	version := flags.String("version", "", "release version")
	outputDir := flags.String("output", "", "directory for manifest and signature")
	_ = flags.Parse(args)
	privateKeyHex := strings.TrimSpace(os.Getenv("EPSGEN_RELEASE_SIGNING_KEY"))
	if *packagePath == "" || *version == "" || privateKeyHex == "" {
		fatal(fmt.Errorf("sign requires --package, --version and EPSGEN_RELEASE_SIGNING_KEY"))
	}
	privateKeyBytes, err := hex.DecodeString(privateKeyHex)
	if err != nil {
		fatal(err)
	}
	if len(privateKeyBytes) == ed25519.SeedSize {
		privateKeyBytes = ed25519.NewKeyFromSeed(privateKeyBytes)
	}
	if len(privateKeyBytes) != ed25519.PrivateKeySize {
		fatal(fmt.Errorf("EPSGEN_RELEASE_SIGNING_KEY must contain a 64-byte Ed25519 private key in hex"))
	}
	privateKey := ed25519.PrivateKey(privateKeyBytes)
	file, err := os.Open(*packagePath)
	if err != nil {
		fatal(err)
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	closeErr := file.Close()
	if err != nil {
		fatal(err)
	}
	if closeErr != nil {
		fatal(closeErr)
	}
	manifest := hostupdate.Manifest{
		Version:    hostupdate.NormalizeVersion(*version),
		Package:    filepath.Base(*packagePath),
		SHA256:     hex.EncodeToString(hash.Sum(nil)),
		Size:       size,
		MinUpdater: "1.0.2",
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		fatal(err)
	}
	encoded = append(encoded, '\n')
	if *outputDir == "" {
		*outputDir = filepath.Dir(*packagePath)
	}
	if err := os.MkdirAll(*outputDir, 0755); err != nil {
		fatal(err)
	}
	base := filepath.Join(*outputDir, "epsgen_"+manifest.Version+".manifest.json")
	if err := os.WriteFile(base, encoded, 0644); err != nil {
		fatal(err)
	}
	signature := ed25519.Sign(privateKey, encoded)
	if err := os.WriteFile(base+".sig", []byte(hex.EncodeToString(signature)+"\n"), 0644); err != nil {
		fatal(err)
	}
	fmt.Println(base)
}

func verify(args []string) {
	flags := flag.NewFlagSet("verify", flag.ExitOnError)
	packagePath := flags.String("package", "", "path to the Debian package")
	manifestPath := flags.String("manifest", "", "path to the signed manifest")
	signaturePath := flags.String("signature", "", "path to the manifest signature")
	_ = flags.Parse(args)
	publicKey := strings.TrimSpace(os.Getenv("EPSGEN_RELEASE_PUBLIC_KEY"))
	if *packagePath == "" || *manifestPath == "" || *signaturePath == "" || publicKey == "" {
		fatal(fmt.Errorf("verify requires --package, --manifest, --signature and EPSGEN_RELEASE_PUBLIC_KEY"))
	}
	manifest, err := hostupdate.VerifyLocalPackage(*manifestPath, *signaturePath, publicKey, *packagePath)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Verified %s %s (%d bytes)\n", manifest.Package, manifest.Version, manifest.Size)
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: epsgen-release keygen | sign --package FILE --version VERSION [--output DIR] | verify --package FILE --manifest FILE --signature FILE")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
