import gzip
import hashlib
import io
import json
import os
import shutil
import sys
import tarfile
import urllib.request

REGISTRY = "https://registry-1.docker.io/v2"
MANIFEST_TYPES = ", ".join([
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
])


def fail(msg):
    sys.stderr.write("routeros-arm32-image.py: " + msg + "\n")
    sys.exit(1)


def token(repo):
    url = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:%s:pull" % repo
    with urllib.request.urlopen(url, timeout=60) as r:
        return json.load(r)["token"]


def fetch(url, tok, accept=None):
    req = urllib.request.Request(url, headers={"Authorization": "Bearer " + tok})
    if accept:
        req.add_header("Accept", accept)
    with urllib.request.urlopen(req, timeout=300) as r:
        return r.read()


def checked(data, digest):
    algo, want = digest.split(":", 1)
    if algo != "sha256" or hashlib.sha256(data).hexdigest() != want:
        fail("content does not have the digest " + digest)
    return data


def remove(path):
    if os.path.isdir(path) and not os.path.islink(path):
        shutil.rmtree(path)
    elif os.path.lexists(path):
        os.unlink(path)


def inside(root, name):
    path = os.path.normpath(os.path.join(root, name))
    if path != root and not path.startswith(root + os.sep):
        fail("layer member escapes the root: " + name)
    return path


def apply_layer(root, blob):
    with tarfile.open(fileobj=gzip.GzipFile(fileobj=io.BytesIO(blob))) as tf:
        members = tf.getmembers()
        for m in members:
            base = os.path.basename(m.name)
            parent = inside(root, os.path.dirname(m.name))
            if base == ".wh..wh..opq":
                if os.path.isdir(parent):
                    for entry in os.listdir(parent):
                        remove(os.path.join(parent, entry))
            elif base.startswith(".wh."):
                remove(inside(root, os.path.join(os.path.dirname(m.name), base[4:])))
        for m in members:
            if os.path.basename(m.name).startswith(".wh."):
                continue
            target = inside(root, m.name)
            if os.path.lexists(target) and not (m.isdir() and os.path.isdir(target) and not os.path.islink(target)):
                remove(target)
            if hasattr(tarfile, "fully_trusted_filter"):
                tf.extract(m, root, numeric_owner=True, filter="fully_trusted")
            else:
                tf.extract(m, root, numeric_owner=True)


def main():
    if len(sys.argv) != 4:
        fail("usage: routeros-arm32-image.py <repository> <manifest digest> <root>")
    repo, digest, root = sys.argv[1], sys.argv[2], os.path.abspath(sys.argv[3])
    tok = token(repo)
    manifest = json.loads(checked(fetch("%s/%s/manifests/%s" % (REGISTRY, repo, digest), tok, MANIFEST_TYPES), digest))
    layers = manifest.get("layers") or fail("the manifest lists no layers")
    remove(root)
    os.makedirs(root)
    for layer in layers:
        if "gzip" not in layer.get("mediaType", ""):
            fail("layer media type is not gzip: " + layer.get("mediaType", ""))
        apply_layer(root, checked(fetch("%s/%s/blobs/%s" % (REGISTRY, repo, layer["digest"]), tok), layer["digest"]))
    print("routeros-arm32-image.py: %s@%s in %s, %d layers" % (repo, digest, root, len(layers)))


main()
