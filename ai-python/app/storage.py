import hashlib
import boto3
from botocore.client import Config

from app.config import get_settings


def get_s3_client():
    settings = get_settings()
    scheme = "https" if settings.MINIO_USE_SSL else "http"
    endpoint = settings.MINIO_ENDPOINT.removeprefix("http://").removeprefix("https://")
    return boto3.client(
        "s3",
        endpoint_url=f"{scheme}://{endpoint}",
        aws_access_key_id=settings.MINIO_ACCESS_KEY,
        aws_secret_access_key=settings.MINIO_SECRET_KEY,
        region_name="us-east-1",
        config=Config(signature_version="s3v4", s3={"addressing_style": "path"}),
    )


def compute_sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def download_bytes(bucket: str, s3_key: str) -> bytes:
    client = get_s3_client()
    resp = client.get_object(Bucket=bucket, Key=s3_key)
    return resp["Body"].read()


def upload_bytes(bucket: str, s3_key: str, data: bytes, content_type: str = "application/pdf") -> str:
    client = get_s3_client()
    client.put_object(
        Bucket=bucket,
        Key=s3_key,
        Body=data,
        ContentType=content_type,
    )
    return compute_sha256(data)


def check_buckets(*buckets: str) -> None:
    client = get_s3_client()
    for bucket in buckets:
        client.head_bucket(Bucket=bucket)

