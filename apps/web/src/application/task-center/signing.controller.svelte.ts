import type {
  Policy,
  SigningEvent,
  SigningKey,
  SigningStatus,
} from '../../api/task-center/signing.types.ts';
import { createSigningMutations, signingAPI } from '../../api/task-center/task-center.browser.ts';

import { message } from './model.ts';
export class SigningController {
  policy = $state<Policy | null>(null);
  status = $state<SigningStatus | null>(null);
  keys = $state<SigningKey[]>([]);
  events = $state<SigningEvent[]>([]);
  busy = $state(false);
  error = $state('');
  notice = $state('');
  refreshError = $state('');
  private readonly mutations = createSigningMutations();
  private async load() {
    const [policy, keys, events, status] = await Promise.all([
      signingAPI.policy(),
      signingAPI.keys(),
      signingAPI.events(),
      signingAPI.status(),
    ]);
    this.policy = policy;
    this.keys = keys;
    this.status = status;
    this.events = events;
  }

  private async action(write?: () => Promise<string>) {
    if (this.busy) return;
    this.busy = true;
    this.error = '';
    this.refreshError = '';
    try {
      if (write) {
        this.notice = '';
        this.notice = await write();
      }
      try {
        await this.load();
        if (!write) this.notice = '';
      } catch (error) {
        this.refreshError = message(error);
      }
    } catch (error) {
      this.error = message(error);
    } finally {
      this.busy = false;
    }
  }
  async refresh() {
    await this.action();
  }
  async save(value: Policy) {
    await this.action(async () => {
      this.policy = await this.mutations.savePolicy(value);
      return '签名策略已保存。';
    });
  }
  async publish() {
    await this.action(async () => {
      const id = await this.mutations.publish();
      return '已发布新公钥：' + id + '。启用后，新请求将使用此密钥签名。';
    });
  }
  async rotate() {
    await this.action(async () => {
      const id = await this.mutations.rotate();
      return '已轮换密钥并发布公钥：' + id + '。';
    });
  }
  async transition(key: SigningKey, action: 'publish' | 'activate' | 'revoke') {
    await this.action(async () => {
      await this.mutations.transition(key.id, action);
      return '密钥状态已更新。';
    });
  }
}
