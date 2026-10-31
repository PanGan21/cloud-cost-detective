## Investigate
- In Amazon SageMaker or Amazon Bedrock, find the changes to {{.Subject}} in the last 60 days: the model, the instance type, or the number of instances.
- In Amazon CloudWatch, compare the invocations and the instance count of {{.Subject}} day by day.
## Change
- Add auto scaling to the endpoint, so that the number of instances follows the invocations.
- If a larger model or a longer prompt caused the rise, check if the result is worth the cost.
