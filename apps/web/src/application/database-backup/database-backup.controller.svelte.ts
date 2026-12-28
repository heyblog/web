import {
  BackupTransportError,
  createBackupTransport,
} from '../../api/database-backup/database-backup.browser.ts';
import { isActiveJob, type RestoreJob } from '../../api/database-backup/database-backup.jobs.ts';
import type { CurrentBackupUpload } from '../../api/database-backup/database-backup.uploads.ts';

import { backupMessage } from './database-backup.messages.ts';
import { BackupUploadController } from './database-backup.upload-controller.svelte.ts';

export function createBackupController(
  transport = createBackupTransport(),
  initial: CurrentBackupUpload | null = null,
) {
  return new BackupController(transport, initial);
}
class BackupController {
  readonly upload: BackupUploadController;
  job = $state<RestoreJob | null>(null);
  busy = $state<'restore' | 'cancel' | 'initialize' | null>(null);
  get initialized() {
    return this.job?.status === 'succeeded' && this.job.initialization === 'initialized';
  }
  get canInitialize() {
    return this.job?.status === 'succeeded' && this.job.initialization === 'pending';
  }
  error = $state<string | null>(null);
  checking = $state(true);
  acceptanceUnknown = $state(false);
  private operation: AbortController | null = null;
  private poll: AbortController | null = null;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private disposed = false;
  private uncertainUpload = false;
  private latestJobID: string | null = null;
  private reviewed: { sha256: string; sourceID: string; targetID: string } | null = null;
  private readonly transport: ReturnType<typeof createBackupTransport>;
  constructor(
    transport: ReturnType<typeof createBackupTransport>,
    initial: CurrentBackupUpload | null,
  ) {
    this.transport = transport;
    this.upload = new BackupUploadController(transport, initial, () => this.refresh());
  }
  get active() {
    return isActiveJob(this.job);
  }
  get blocked() {
    return (
      this.busy !== null ||
      this.upload.blocked ||
      this.active ||
      this.checking ||
      this.acceptanceUnknown
    );
  }
  get restoration() {
    return this.job?.status === 'succeeded' ? this.job.result : null;
  }
  async startUpload() {
    if (this.blocked) return;
    this.job = null;
    this.reviewed = null;
    this.error = null;
    await this.upload.start();
  }
  async initializeTasks() {
    const job = this.job;
    if (job?.status !== 'succeeded' || !this.canInitialize || this.blocked) return;
    this.busy = 'initialize';
    this.error = null;
    this.operation = new AbortController();
    try {
      await this.transport.initializeTasks(job.id, this.operation.signal);
      if (!this.disposed && this.job?.id === job.id)
        this.job = { ...job, initialization: 'initialized' };
    } catch (error) {
      if (!(error instanceof BackupTransportError)) throw error;
      if (this.disposed) return;
      const uncertain = error.status === 0 || error.status >= 500 || error.status === 408;
      if (uncertain || error.code === 'database_backup_restore_job_mismatch') {
        await this.refresh();
        if (this.disposed || this.initialized || this.job?.id !== job.id) return;
      }
      this.error = backupMessage(uncertain ? 'initialize_outcome_unknown' : error.code);
    } finally {
      this.busy = null;
      this.operation = null;
    }
  }
  async restore(sourceID: string, confirmation: string) {
    const inspection = this.upload.inspection;
    if (
      !this.upload.session ||
      !inspection?.can_restore ||
      this.blocked ||
      confirmation !== '确认覆盖' ||
      !inspection.source_admins.some((admin) => admin.id === sourceID && admin.issues.length === 0)
    )
      return;
    this.reviewed = {
      sha256: inspection.sha256,
      sourceID,
      targetID: inspection.retained_system_admin_id,
    };
    this.busy = 'restore';
    this.error = null;
    this.job = null;
    this.operation = new AbortController();
    try {
      this.accept(
        await this.transport.restore(
          this.upload.session.id,
          inspection.sha256,
          sourceID,
          confirmation,
          this.operation.signal,
        ),
      );
    } catch (error) {
      this.report(error);
      if (
        !this.disposed &&
        error instanceof BackupTransportError &&
        (error.code === 'restore_outcome_unknown' || error.code === 'database_backup_busy')
      ) {
        this.uncertainUpload = error.code === 'restore_outcome_unknown';
        this.acceptanceUnknown = true;
        await this.refresh();
      }
    } finally {
      this.upload.inspection = null;
      this.busy = null;
      this.operation = null;
    }
  }
  async refresh() {
    if (this.disposed || (this.checking && this.poll)) return;
    clearTimeout(this.timer);
    this.poll?.abort();
    this.poll = new AbortController();
    this.checking = true;
    try {
      const [result] = await Promise.all([
        this.transport.current(this.poll.signal),
        this.upload.refresh(this.poll.signal),
      ]);
      if (this.disposed) return;
      if (
        this.uncertainUpload &&
        (!result.job ||
          result.job.upload_id !== this.upload.session?.id ||
          result.job.id === this.latestJobID)
      ) {
        this.error = backupMessage('restore_outcome_unknown');
        return;
      }
      this.uncertainUpload = false;
      this.acceptanceUnknown = false;
      this.error = null;
      const upload = this.upload.session;
      if (result.job && (!upload || result.job.upload_id === upload.id)) this.accept(result.job);
      else {
        this.job = null;
        if (upload?.state === 'unknown' || upload?.state === 'restoring') {
          this.acceptanceUnknown = true;
          this.error = backupMessage('restore_outcome_unknown');
        }
      }
    } catch (error) {
      this.report(error);
      this.acceptanceUnknown = true;
    } finally {
      this.checking = false;
      this.poll = null;
    }
  }
  async cancel() {
    if (this.job?.status !== 'running' || this.busy !== null) return;
    this.busy = 'cancel';
    this.error = null;
    clearTimeout(this.timer);
    this.poll?.abort();
    this.operation = new AbortController();
    try {
      const job = await this.transport.cancel(this.job.id, this.operation.signal);
      this.accept(job);
      if (!isActiveJob(job)) await this.upload.refresh(this.operation.signal);
    } catch (error) {
      this.report(error);
      this.schedule();
    } finally {
      this.busy = null;
      this.operation = null;
    }
  }
  private accept(job: RestoreJob) {
    if (this.disposed) return;
    if (
      job.status === 'succeeded' &&
      this.reviewed &&
      (job.result.sha256 !== this.reviewed.sha256 ||
        job.result.admin_mapping.source_id !== this.reviewed.sourceID ||
        job.result.admin_mapping.target_id !== this.reviewed.targetID)
    ) {
      this.job = null;
      this.error = backupMessage('restore_outcome_unknown');
      this.acceptanceUnknown = true;
      return;
    }
    this.job = job;
    const upload = this.upload.session;
    if (isActiveJob(job) && upload && upload.id === job.upload_id)
      this.upload.session = { ...upload, state: 'restoring', job_id: job.id };
    this.latestJobID = job.id;
    if (job.status === 'unknown') {
      this.acceptanceUnknown = true;
      this.error = backupMessage('restore_outcome_unknown');
    } else if (job.status === 'failed') this.error = backupMessage(job.error_code);
    this.schedule();
  }
  private schedule() {
    clearTimeout(this.timer);
    if (this.active && !this.disposed)
      this.timer = setTimeout(() => {
        void this.update();
      }, 1000);
  }
  private async update() {
    if (!this.job || this.disposed) return;
    const poll = new AbortController();
    this.poll = poll;
    try {
      const job = await this.transport.job(this.job.id, poll.signal);
      if (!poll.signal.aborted) {
        this.error = null;
        this.accept(job);
        if (!isActiveJob(job)) await this.upload.refresh(poll.signal);
      }
    } catch (error) {
      if (!poll.signal.aborted) {
        this.report(error);
        this.schedule();
      }
    } finally {
      if (this.poll === poll) this.poll = null;
    }
  }
  private report(error: unknown) {
    if (error instanceof BackupTransportError) {
      if (!this.disposed) this.error = backupMessage(error.code);
    } else throw error;
  }
  dispose() {
    this.disposed = true;
    this.upload.dispose();
    clearTimeout(this.timer);
    this.operation?.abort();
    this.poll?.abort();
  }
}
