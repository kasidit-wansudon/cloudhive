# ==============================================================================
# CloudHive — Terraform Outputs
# ==============================================================================

output "cluster_endpoint" {
  description = "EKS cluster API endpoint"
  value       = module.eks.cluster_endpoint
}

output "cluster_name" {
  description = "EKS cluster name"
  value       = module.eks.cluster_name
}

output "cluster_certificate_authority_data" {
  description = "Base64-encoded certificate data for the EKS cluster"
  value       = module.eks.cluster_certificate_authority_data
  sensitive   = true
}

output "db_endpoint" {
  description = "RDS PostgreSQL connection endpoint"
  value       = aws_db_instance.cloudhive.endpoint
}

output "db_name" {
  description = "RDS PostgreSQL database name"
  value       = aws_db_instance.cloudhive.db_name
}

output "redis_endpoint" {
  description = "ElastiCache Redis primary endpoint"
  value       = aws_elasticache_replication_group.cloudhive.primary_endpoint_address
}

output "s3_bucket" {
  description = "S3 storage bucket name"
  value       = aws_s3_bucket.storage.id
}

output "s3_bucket_arn" {
  description = "S3 storage bucket ARN"
  value       = aws_s3_bucket.storage.arn
}

output "vpc_id" {
  description = "VPC identifier"
  value       = module.vpc.vpc_id
}
