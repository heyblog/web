import {
  disableAdapterListener,
  loadWebServerConfig,
  WebEnvironmentError,
} from './config.server.ts';

try {
  loadWebServerConfig();
  disableAdapterListener();
} catch (error) {
  if (!(error instanceof WebEnvironmentError)) throw error;
  console.error(error.message);
  process.exit(1);
}
