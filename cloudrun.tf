module "api" {
  source = "git::https://github.com/rjones18/GCP-CLOUDRUNNER-TERRAFORM-MODULE.git?ref=v1.0.0"

  project_id            = var.project_id
  location              = var.location
  name                  = "my-weather-app"
  image                 = "gcr.io/${var.project_id}/simple-go-app:${var.image_tag}"
  service_account_email = google_service_account.cloud_run_sa.email

  env = {
    ENVIRONMENT = var.environment
  }

  min_instance_count = 0
  max_instance_count = 5

  # Public website: anyone can load it. (The module's default; stated here so it's explicit.)
  allow_unauthenticated = true
}
