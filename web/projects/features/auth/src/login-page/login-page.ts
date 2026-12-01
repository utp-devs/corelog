import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Injector,
  afterNextRender,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from '@angular/core';
import {
  AbstractControl,
  FormControl,
  FormGroup,
  ReactiveFormsModule,
  Validators,
} from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import {
  AuthStore,
  ConsentStore,
  HOME_URL,
  LOCATION_ASSIGN,
  SessionService,
  applyServerErrors,
  asApiError,
  safeRedirect,
} from '@corelog/core';
import { PasswordInput } from '@corelog/ui/password-input';
import { Button } from 'primeng/button';

import { authErrorMessage } from '../auth-messages';
import { focusFirstInvalid, goAfterAuth } from '../auth-navigation';
import { AuthAlert } from '../shared/auth-alert';
import { AuthControl, AuthField } from '../shared/auth-field';
import { AuthLayout } from '../shared/auth-layout';
import {
  OidcLoginService,
  failureStatus,
  oidcSessionFailureMessage,
} from '../oidc-login/oidc-login.service';
import { parseOidcRequest } from '../oidc-login/oidc-request';

const EMAIL_MESSAGE = 'Introduce un correo electrónico válido';
const PASSWORD_MESSAGE = 'La contraseña es obligatoria';
const SESSION_EXPIRED_MESSAGE = 'Tu sesión ha caducado. Vuelve a iniciar sesión.';

/**
 * Where the provider flow stands. `consents` waits for the pending legal documents (the consent gate
 * is shown by the app root); `connecting` calls POST /oidc/session; `failed` offers a retry.
 */
type OidcPhase = 'idle' | 'consents' | 'connecting' | 'failed';

interface OidcFailure {
  readonly message: string;
}

/**
 * Sign-in screen. Server field details are shown under their fields; other failures in a banner.
 * With a valid `request` query parameter (the identity provider sent the browser here) a successful
 * sign-in also starts a session on the API and resumes the provider flow with a full-page navigation.
 */
@Component({
  selector: 'app-login-page',
  imports: [
    ReactiveFormsModule,
    AuthLayout,
    AuthAlert,
    AuthField,
    AuthControl,
    PasswordInput,
    Button,
    RouterLink,
  ],
  templateUrl: './login-page.html',
  styleUrl: './login-page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LoginPage {
  private readonly auth = inject(AuthStore);
  private readonly router = inject(Router);
  private readonly injector = inject(Injector);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly home = inject(HOME_URL);
  private readonly assign = inject(LOCATION_ASSIGN);
  private readonly session = inject(SessionService);
  private readonly consents = inject(ConsentStore);
  private readonly oidc = inject(OidcLoginService);

  private readonly route = inject(ActivatedRoute);
  protected readonly returnUrl = this.route.snapshot.queryParamMap.get('returnUrl');
  /** Provider request of the identity service. Malformed values are ignored. */
  private readonly oidcRequest = parseOidcRequest(this.route.snapshot.queryParamMap.get('request'));
  /** Shown when the session was closed from another device. */
  protected readonly sessionClosedNotice =
    this.route.snapshot.queryParamMap.get('reason') === 'session_revoked'
      ? 'Tu sesión fue cerrada desde otro dispositivo'
      : null;
  protected readonly registerQuery: Readonly<Record<string, string>> = this.returnUrl
    ? { returnUrl: this.returnUrl }
    : {};

  protected readonly emailMessages = { required: EMAIL_MESSAGE, email: EMAIL_MESSAGE };
  protected readonly passwordMessages = { required: PASSWORD_MESSAGE };

  protected readonly form = new FormGroup({
    email: new FormControl('', {
      nonNullable: true,
      validators: [Validators.required, Validators.email],
    }),
    password: new FormControl('', { nonNullable: true, validators: [Validators.required] }),
  });

  protected readonly challenge = this.auth.twoFactorChallenge;
  /** The second step asks for a recovery code instead of the six digits of the app. */
  protected readonly useRecovery = signal(false);
  protected readonly codeMessages = { required: 'Introduce el código' };
  protected readonly codeForm = new FormGroup({
    code: new FormControl('', { nonNullable: true, validators: [Validators.required] }),
  });

  protected readonly submitted = signal(false);
  protected readonly submitting = signal(false);
  protected readonly formError = signal<string | null>(null);

  protected readonly oidcPhase = signal<OidcPhase>('idle');
  protected readonly oidcFailure = signal<OidcFailure | null>(null);
  protected readonly oidcBusy = computed(
    () => this.oidcPhase() === 'consents' || this.oidcPhase() === 'connecting',
  );
  protected readonly oidcStatusText = computed(() =>
    this.oidcPhase() === 'consents'
      ? 'Acepta los documentos pendientes para continuar con el inicio de sesión.'
      : 'Continuando con el inicio de sesión…',
  );

  constructor() {
    // Already signed in when the provider sent the browser here: skip the credentials form.
    if (this.oidcRequest !== null && this.session.isAuthenticated()) {
      this.continueOidc();
    }
    // Continues once the pending legal documents have been accepted.
    effect(() => {
      if (this.oidcPhase() === 'consents' && !this.consents.hasPending()) {
        untracked(() => this.connect());
      }
    });
  }

  /** Detail the server attached to the field, if any. */
  protected serverError(control: AbstractControl): string | undefined {
    return control.getError('server') ?? undefined;
  }

  protected async onSubmit(): Promise<void> {
    if (this.submitting()) return;
    this.submitted.set(true);
    this.formError.set(null);
    // Drops server errors from the previous attempt so they do not block the next submit.
    Object.values(this.form.controls).forEach((control) => control.updateValueAndValidity());
    if (this.form.invalid) {
      afterNextRender(() => focusFirstInvalid(this.host.nativeElement), {
        injector: this.injector,
      });
      return;
    }

    this.submitting.set(true);
    try {
      await this.auth.login(this.form.getRawValue());
      if (this.challenge()) {
        // The account asks for a second step: show it with a fresh form.
        this.submitted.set(false);
        this.codeForm.reset();
        this.focusCode();
        return;
      }
      this.afterSignIn();
    } catch (error) {
      if (!applyServerErrors(this.form, asApiError(error))) {
        this.formError.set(authErrorMessage(error, 'login'));
      }
    } finally {
      this.submitting.set(false);
    }
  }

  /** Second step: sends the code (or the recovery code) with the challenge of the first step. */
  protected async onVerify(): Promise<void> {
    if (this.submitting()) return;
    this.submitted.set(true);
    this.formError.set(null);
    const value = this.codeForm.controls.code.value.trim();
    if (value === '') {
      this.focusCode();
      return;
    }
    this.submitting.set(true);
    try {
      await this.auth.completeTwoFactor(
        this.useRecovery() ? { recoveryCode: value } : { code: value },
      );
      this.afterSignIn();
    } catch (error) {
      this.formError.set(authErrorMessage(error, 'login'));
      if (!this.challenge()) {
        // The challenge expired: back to the credentials with the reason shown.
        this.submitted.set(false);
        this.codeForm.reset();
      } else {
        this.codeForm.reset();
        this.focusCode();
      }
    } finally {
      this.submitting.set(false);
    }
  }

  protected toggleRecovery(): void {
    this.useRecovery.update((value) => !value);
    this.codeForm.reset();
    this.formError.set(null);
    this.focusCode();
  }

  protected backToCredentials(): void {
    this.auth.cancelTwoFactor();
    this.codeForm.reset();
    this.useRecovery.set(false);
    this.formError.set(null);
    this.submitted.set(false);
  }

  /** Retries the provider step after a failure (session or navigation). */
  protected retryOidc(): void {
    this.connect();
  }

  private afterSignIn(): void {
    if (this.oidcRequest !== null) {
      this.continueOidc();
      return;
    }
    goAfterAuth(safeRedirect(this.returnUrl, this.home), this.router, this.assign);
  }

  /** Starts the provider step, or waits for the consent gate when legal documents are pending. */
  private continueOidc(): void {
    if (this.consents.hasPending()) {
      this.oidcPhase.set('consents');
      return;
    }
    this.connect();
  }

  private connect(): void {
    const request = this.oidcRequest;
    if (request === null) return;
    const token = this.session.token();
    if (token === null) {
      // The session ended while waiting (for example, the consent gate was declined): sign in again.
      this.oidcPhase.set('idle');
      this.formError.set(SESSION_EXPIRED_MESSAGE);
      return;
    }
    this.oidcPhase.set('connecting');
    this.oidcFailure.set(null);
    this.oidc.establishSession(token).subscribe({
      next: () => this.assign(this.oidc.authorizeUrl(request)),
      error: (error: unknown) => this.onSessionFailure(failureStatus(error)),
    });
  }

  private onSessionFailure(status: number): void {
    if (status === 401) {
      // The API no longer accepts the session: end it here and ask for the credentials again.
      this.auth.logout();
      this.oidcPhase.set('idle');
      this.formError.set(SESSION_EXPIRED_MESSAGE);
      return;
    }
    this.oidcFailure.set({ message: oidcSessionFailureMessage(status) });
    this.oidcPhase.set('failed');
    afterNextRender(
      () =>
        this.host.nativeElement
          .querySelector<HTMLElement>('[data-testid="oidc-retry"] button')
          ?.focus(),
      { injector: this.injector },
    );
  }

  private focusCode(): void {
    afterNextRender(
      () =>
        this.host.nativeElement
          .querySelector<HTMLInputElement>('[data-testid="two-factor-code"]')
          ?.focus(),
      { injector: this.injector },
    );
  }
}
