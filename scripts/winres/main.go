// Command winres writes PE version information for Windows CLI releases.
package main

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: winres ARCH VERSION OUTPUT")
	}
	arch, tag := winres.Arch(os.Args[1]), os.Args[2]
	if arch != winres.ArchAMD64 && arch != winres.ArchARM64 {
		log.Fatal("unsupported Windows architecture")
	}
	parts := strings.Split(tag, ".")
	if len(parts) != 3 {
		log.Fatal("expected major.minor.patch")
	}
	var numbers [4]uint16
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			log.Fatal(err)
		}
		numbers[i] = uint16(value)
	}
	info := version.Info{FileVersion: numbers, ProductVersion: numbers}
	for _, pair := range [][2]string{
		{version.ProductName, "Kerynex CLI"},
		{version.FileDescription, "Kerynex CLI"},
		{version.OriginalFilename, "kerynex-cli.exe"},
		{version.FileVersion, tag},
		{version.ProductVersion, tag},
	} {
		if err := info.Set(version.LangDefault, pair[0], pair[1]); err != nil {
			log.Fatal(err)
		}
	}
	var resources winres.ResourceSet
	resources.SetVersionInfo(info)
	output, err := os.OpenFile(os.Args[3], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	if err := resources.WriteObject(output, arch); err != nil {
		log.Fatal(err)
	}
	if err := output.Close(); err != nil {
		log.Fatal(err)
	}
}
