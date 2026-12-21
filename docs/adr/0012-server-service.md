# Server configuration and service registration

Server settings remain environment variables (ADR 0008). An optional dotenv file populates missing process variables before Go toolchain discovery and the OpenTelemetry SDK run. Generate it from typed defaults and field descriptions to keep one definition per setting. Foreground use keeps the historical listener. A newly installed service starts on loopback. Treat both the file and the executable as trusted administrator inputs.

Follow GitLab Runner's division of responsibilities. The installer or operator owns the executable and account. The service command registers a stable path and an absolute file argument with kardianos/service. A missing registered file stops the managed process so that removal of authentication settings cannot silently expose the foreground listener. Installation and removal preserve local changes and shared GOCACHE data (ADR 0003). Service status describes the manager's view. HTTP readiness is checked separately.

Unix managers send termination signals to the foreground server. Windows SCM needs a service entry point. Both drive the same cancellable server lifecycle, including the final metrics push and trace flush.
