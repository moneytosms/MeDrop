`noble-link.js` is schnorr signatures from [@noble/curves](https://github.com/paulmillr/noble-curves) 2.5.2 and SHA-256 from [@noble/hashes](https://github.com/paulmillr/noble-hashes) 2.5.1 (both MIT, see `LICENSE.noble`), bundled unchanged by esbuild 0.28.2. The introduction servers take only schnorr-signed events, and the browser's own SHA-256 cannot hash a file piece by piece.

npm integrity of the source packages:

- curves: `sha512-3bU/EFdhd0MOqZOtnbY3LleUMT4ZFoGJxSWo8vZkmDnsxcQ3iUPHJ0F9PV6nQHo3RAaAG9VGy/OJYQUCk93meQ==`
- hashes: `sha512-mhnBGOEFngMqupzVZ3fN0kiDrb5SMM9mXnG3FE4FlUSR+wRlaUr1P5GGvTc7aaiZfW5ZtDwPMILuy7IyNpIE4g==`

To rebuild, in an empty folder:

```sh
npm install --ignore-scripts @noble/curves@2.5.2 @noble/hashes@2.5.1 esbuild@0.28.2
echo "export {schnorr} from '@noble/curves/secp256k1.js'; export {sha256} from '@noble/hashes/sha2.js';" > entry.js
npx esbuild entry.js --bundle --minify --format=iife --global-name=noble --target=safari16 --legal-comments=inline --outfile=noble-link.js
```
