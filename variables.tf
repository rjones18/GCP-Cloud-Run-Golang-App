variable "project_id" {
  type        = string
  description = "GCP project ID where Cloud Run will be deployed."
}

variable "location" {
  type        = string
  description = "GCP region for Cloud Run (e.g. us-central1)."
}

variable "image_tag" {
  type        = string
  description = "Container image tag to deploy (the commit SHA). The pipeline passes -var image_tag=$SHORT_SHA; the default is the image that was live before this pipeline existed, so a manual apply without it changes nothing."
  default     = "addb71f"
}

variable "environment" {
  type        = string
  description = "Deployment environment name."
  default     = "dev"
}

variable "invoker_email" {
  type        = string
  description = "Email allowed to invoke the Cloud Run service."
  default     = null
}

variable "secret_ids" {
  type        = list(string)
  description = "List of Secret Manager secret IDs this service can access."
  default     = []
}

