"""Build local CLI archives and a release manifest. This command never uploads."""
import argparse
import datetime
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile


NOTICE_NAME = 'THIRD_PARTY_NOTICES.txt'
NOTICE_PATTERN = re.compile(r'(?:licen[cs]e|copying|copyright|notice|patents)(?:[_.-].*)?', re.I)


def notices(env):
    """Use the target's package graph, including the Go runtime's vendored code."""
    def go(*args):
        return subprocess.check_output(['go', *args], env=env, text=True).strip()

    goroot = Path(go('env', 'GOROOT'))
    sections = ['Kerynex CLI third-party notices']
    modules = {}
    vendor = set()
    template = ('{{if .Standard}}std|{{.ImportPath}}'
                '{{else if .Module}}{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}'
                '{{else}}unknown|{{.ImportPath}}{{end}}')
    for line in go('list', '-mod=readonly', '-deps', '-f', template, '.').splitlines():
        if line.startswith('std|'):
            name = line.split('|')[1]
            if name.startswith('vendor/'):
                vendor.add(name)
            continue
        module, version, directory = line.split('|')
        if module in ('github.com/kerynex/kerynex-cli', 'github.com/kerynex/kerynex-proto'):
            continue
        if not version or not directory:
            raise ValueError(f'Missing module information for {module}')
        modules[module] = (version, Path(directory))

    def add(title, root, files):
        if not files:
            raise ValueError(f'No notice files for {title}')
        sections.append('=== ' + title + ' ===')
        for f in sorted(files):
            if f.is_symlink() or not f.is_file() or not f.stat().st_size:
                raise ValueError(f'Invalid notice for {title}')
            sections.append(f.relative_to(root).as_posix() + '\n' + f.read_bytes().decode('utf-8'))

    # Some package managers install the Go license one level above GOROOT.
    license_file = goroot / 'LICENSE'
    if not license_file.is_file():
        license_file = goroot.parent / 'LICENSE'
    if b'The Go Authors' not in license_file.read_bytes():
        raise ValueError('Missing Go license')
    add('Go ' + go('env', 'GOVERSION'), license_file.parent, [license_file])
    if (goroot / 'PATENTS').is_file():
        add('Go patent grant', goroot, [goroot / 'PATENTS'])
    roots = set()
    for name in sorted(vendor):
        directory = goroot / 'src' / name
        while directory != goroot / 'src' / 'vendor' and not (directory / 'LICENSE').is_file():
            directory = directory.parent
        if not (directory / 'LICENSE').is_file():
            raise ValueError(f'Missing vendored license for {name}')
        roots.add(directory)
    for root in sorted(roots):
        add('Go ' + root.relative_to(goroot / 'src').as_posix(), root,
            [f for f in root.iterdir() if NOTICE_PATTERN.fullmatch(f.name)])
    for module, (version, root) in sorted(modules.items()):
        files = [f for f in root.rglob('*') if NOTICE_PATTERN.fullmatch(f.name) and f.is_file()]
        supplement = (module, version) == ('github.com/mattn/go-localereader', 'v0.0.1')
        if supplement:
            # This release carries its MIT declaration and author only in the README.
            files.append(root / 'README.md')
        add(module + ' ' + version, root, files)
        if supplement:
            # Upstream added LICENSE without changing the tagged sources.
            path = Path(__file__).resolve().parents[1] / 'third-party' / 'go-localereader-LICENSE.txt'
            if path.parent.is_symlink() or path.is_symlink() or not path.is_file():
                raise ValueError(f'Missing supplemental license for {module}')
            data = path.read_bytes()
            if hashlib.sha256(data).hexdigest() != 'dceede03550621e65ec7b79fcba87cf6dbb9d31132a8ae71a8fe8ceec0af7da3':
                raise ValueError(f'Invalid supplemental license for {module}')
            sections.append('Supplemental license from https://github.com/mattn/go-localereader/blob/'
                            '2491eb6c1c75720122ef321ed7acc3a8d9de95b1/LICENSE\n' + data.decode('utf-8'))
    return '\n\n'.join(sections) + '\n'


def stage_sources(directory, content, platform, arch, version):
    """Build a clean module with embedded notices and target-specific resources."""
    root = directory / 'src'
    root.mkdir()
    for path in [Path('go.mod'), Path('go.sum'), *Path('.').glob('*.go'),
                 *Path('cmd').rglob('*.go'), *Path('internal').rglob('*.go')]:
        if path.name.endswith('_test.go'):
            continue
        (root / path.parent).mkdir(parents=True, exist_ok=True)
        shutil.copyfile(path, root / path)
    literal = json.dumps(content, ensure_ascii=False)
    (root / 'cmd/notices_generated.go').write_text(
        'package cmd\nfunc init() { thirdPartyNotices = ' + literal + ' }\n', encoding='utf-8')
    if platform == 'windows':
        # Go's linker needs a physical resource file. Keep it out of the working tree.
        resource = root / f'version_windows_{arch}.syso'
        subprocess.run(['go', 'run', '-mod=readonly', '.', arch, version, resource],
                       cwd='scripts/winres', env=dict(os.environ, GOWORK='off'), check=True)
    return root


def build(root, version, base, metadata, platform, arch):
    host = {"darwin": "macos"}.get(platform, platform)
    cpu = {"amd64": "x86_64"}.get(arch, arch)
    name = 'kerynex-cli' + ('.exe' if platform == 'windows' else '')
    module = "github.com/kerynex/kerynex-cli/internal/version"
    flags = f"-s -w -X {module}.GitVersion=v{version} -X {module}.ReleasesBaseURL={metadata}"
    env = dict(os.environ, GOWORK='off', CGO_ENABLED='0', GOOS=platform, GOARCH=arch)
    with tempfile.TemporaryDirectory() as directory:
        binary = Path(directory) / name
        content = notices(env)
        source = stage_sources(Path(directory), content, platform, arch, version)
        data = content.encode('utf-8')
        subprocess.run(['go', 'build', '-mod=readonly', '-trimpath', '-buildvcs=false',
                        '-ldflags', flags, '-o', binary, '.'], check=True, cwd=source, env=env)
        prefix = f'kerynex-cli-{version}-{host}-{cpu}'
        if platform == 'windows':
            target = root / (prefix + '.zip')
            with zipfile.ZipFile(target, 'x', compression=zipfile.ZIP_DEFLATED) as archive:
                entry = zipfile.ZipInfo(name)
                entry.create_system = 3
                entry.external_attr = 0o100755 << 16
                entry.compress_type = zipfile.ZIP_DEFLATED
                with binary.open('rb') as src, archive.open(entry, 'w') as dst:
                    shutil.copyfileobj(src, dst)
                notice = zipfile.ZipInfo(NOTICE_NAME)
                notice.create_system = 3
                notice.external_attr = 0o100644 << 16
                archive.writestr(notice, data, compress_type=zipfile.ZIP_DEFLATED)
        else:
            target = root / (prefix + '.tar.gz')
            # Never copy the builder's UID, local user name or host timestamps.
            entry = tarfile.TarInfo(name)
            entry.size = binary.stat().st_size
            entry.mode = 0o755
            with target.open('xb') as output, gzip.GzipFile(filename='', mode='wb', fileobj=output, mtime=0) as stream:
                with tarfile.open(fileobj=stream, mode='w') as archive, binary.open('rb') as src:
                    archive.addfile(entry, src)
                    notice = tarfile.TarInfo(NOTICE_NAME)
                    notice.size = len(data)
                    notice.mode = 0o644
                    archive.addfile(notice, io.BytesIO(data))
            with tarfile.open(target) as archive:
                if any(m.uid or m.gid or m.uname or m.gname or m.pax_headers for m in archive):
                    raise ValueError('Unexpected host metadata in release archive')
    digest = hashlib.sha256(target.read_bytes()).hexdigest()
    print(target.name, flush=True)
    return dict(platform=host, arch=cpu, available=True, download_url=base+'/'+target.name,
                checksum_sha256=digest, size_bytes=target.stat().st_size)

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('output', type=Path)
    parser.add_argument('--version', default='0.1.0')
    parser.add_argument('--metadata', default='https://kerynex.codectn.com/releases')
    parser.add_argument('--assets')
    args = parser.parse_args()
    if not re.fullmatch(r'(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}', args.version):
        parser.error("Use a numeric release version without the v prefix")
    base = args.assets or f'https://github.com/kerynex/kerynex-cli/releases/download/v{args.version}'
    if any(int(part) > 65535 for part in args.version.split('.')):
        parser.error('Windows version components must fit in 16 bits')
    for url in (base, args.metadata):
        if not re.fullmatch(r'https://[A-Za-z0-9.-]+(?::[0-9]+)?(?:/[A-Za-z0-9._~-]+)*', url):
            parser.error('Expected an HTTPS base URL without credentials or a trailing slash')
    output = args.output.resolve()
    os.chdir(Path(__file__).resolve().parents[1])
    output.mkdir(parents=True, exist_ok=False)
    assets = [build(output, args.version, base, args.metadata, platform, arch)
              for platform in ('darwin', 'linux', 'windows') for arch in ('amd64', 'arm64')]
    manifest = dict(version=args.version, release_date=datetime.date.today().isoformat(), assets=assets)
    (output/'cli.json').write_text(json.dumps(manifest, indent=2)+'\n', encoding='utf-8')
    (output/'SHA256SUMS').write_text(''.join(
        a['checksum_sha256']+'  '+a['download_url'].split('/')[-1]+'\n' for a in assets), encoding='utf-8')

if __name__ == '__main__':
    main()
