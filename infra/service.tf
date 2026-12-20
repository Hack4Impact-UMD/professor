# Set by the deploy workflow to the commit SHA it built and pushed.
variable "professor_image_tag" {
  type = string
}

resource "google_service_account" "professor_service" {
  account_id      = local.professor_service_account_id
  deletion_policy = "ABANDON"
  description     = "Role for Professor autograder"
  display_name    = local.professor_service_name
  project         = local.project_id
}

resource "google_project_iam_member" "professor_service_datastore_user" { // firestore permission 
  project = local.project_id
  role    = "roles/datastore.user"
  member  = "serviceAccount:${google_service_account.professor_service.email}"
}

resource "google_secret_manager_secret" "professor_github_pat" {
  project   = local.project_id
  secret_id = "PROFESSOR_GITHUB_PAT"
  replication {
    auto {
    }
  }
}

resource "google_secret_manager_secret_iam_member" "professor_service_github_pat_accessor" {
  project   = local.project_id
  secret_id = google_secret_manager_secret.professor_github_pat.secret_id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.professor_service.email}"
}

resource "google_cloud_run_v2_service" "professor" {
  deletion_policy     = "ABANDON"
  deletion_protection = true
  ingress             = "INGRESS_TRAFFIC_ALL"
  location            = local.region
  name                = local.professor_service_name
  project             = local.project_id
  # Sandboxes are a preview feature.
  launch_stage = "BETA"

  scaling {
    max_instance_count = 10
  }

  template {
    max_instance_request_concurrency = 1
    # Required by sandboxes; set explicitly so plans don't fight the API's choice.
    execution_environment = "EXECUTION_ENVIRONMENT_GEN2"
    service_account       = google_service_account.professor_service.email
    timeout               = "900s"

    containers {
      image = "${local.region}-docker.pkg.dev/${local.project_id}/${local.artifact_repository_id}/${local.professor_service_name}:${var.professor_image_tag}"
      name  = "${local.professor_service_name}-1"

      # Grading runs untrusted code in Cloud Run sandboxes (sandbox.CloudRunSandbox).
      sandbox_launcher = true

      env {
        name = "GITHUB_PAT"

        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.professor_github_pat.secret_id
            version = "latest"
          }
        }
      }

      env {
        name  = "PROJECT_ID"
        value = local.project_id
      }

      ports {
        container_port = 8000
        name           = "http1"
      }

      resources {
        cpu_idle = true
        limits = {
          cpu    = "2"
          memory = "4Gi"
        }
        startup_cpu_boost = true
      }

      startup_probe {
        failure_threshold = 1
        period_seconds    = 240
        timeout_seconds   = 240

        tcp_socket {
          port = 8000
        }
      }
    }

    scaling {
      max_instance_count = 10
    }
  }

  traffic {
    percent = 100
    type    = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
  }
}

output "professor_service_url" {
  value = google_cloud_run_v2_service.professor.uri
}
