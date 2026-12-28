import { p256 } from '@noble/curves/nist.js';

import type { ES256Verifier, KeyOptions } from './jwks.ts';

export const edgeKeys = {
  importPoint(point): ES256Verifier {
    if (!p256.utils.isValidPublicKey(point, false)) throw new Error('Invalid P-256 point');
    // Go signs the JWT input with SHA-256 and emits both valid S ranges in compact R || S.
    return (signature, message) =>
      p256.verify(signature, message, point, { format: 'compact', prehash: true, lowS: false });
  },
} satisfies KeyOptions;
